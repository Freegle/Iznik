package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	fiberadapter "github.com/awslabs/aws-lambda-go-api-proxy/fiber"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/embedding"
	"github.com/freegle/iznik-server-go/emailtracking"
	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/router"
	"github.com/freegle/iznik-server-go/user"
	_ "github.com/go-sql-driver/mysql"
	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/compress"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"time"
)

// Package main is the main entry point for the Iznik API server.
//
// The API documentation is available at /swagger/ when the server is running.

var fiberLambda *fiberadapter.FiberLambda

// skipCompression is true for the routes the compress middleware must not touch.
func skipCompression(path string) bool {
	return (strings.HasPrefix(path, "/api/modtools/user/") || strings.HasPrefix(path, "/apiv2/modtools/user/")) &&
		strings.HasSuffix(path, "/dump")
}

func main() {
	runtime.GOMAXPROCS(runtime.NumCPU() * 8)

	// This runs on the server where the timezone should be set to UTC.  Make sure that's also true when we're
	// running in development.
	loc, _ := time.LoadLocation("UTC")
	time.Local = loc

	app := fiber.New(fiber.Config{
		ReadBufferSize:  8192,
		WriteBufferSize: 8192,
		// Trust proxy headers for client IP extraction.
		// When behind HAProxy/Traefik/nginx, the real client IP is in X-Forwarded-For.
		// This makes c.IP() return the real client IP instead of the proxy's IP.
		ProxyHeader: "X-Forwarded-For",
		ErrorHandler: func(ctx *fiber.Ctx, err error) error {
			// Map this to a standardised error response.
			code := fiber.StatusInternalServerError

			var e *fiber.Error
			if errors.As(err, &e) {
				code = e.Code
			}

			// Log server errors, dropped connections and 400s so we can
			// diagnose them. A dropped connection is labelled as such rather
			// than as a 502 we served - see misc.ErrorLogLabel.
			if label := misc.ErrorLogLabel(err, code); label != "" {
				fmt.Printf("%s %d %s %s: %v\n", label, code, ctx.Method(), misc.LoggedURL(ctx), err)
			}

			return ctx.Status(code).JSON(fiber.Map{
				"error":   code,
				"message": err.Error(),
			})
		},
	})

	// Recover from panics so they return 500 instead of crashing the server.
	app.Use(recover.New(recover.Config{
		EnableStackTrace: true,
	}))

	// Undo request body compression, with a limit, before anything reads the body.
	app.Use(misc.NewRequestDecodeMiddleware(app.Config().BodyLimit))

	// Use compression unless we're inside the Docker environment.
	if !strings.Contains(os.Getenv("USER_SITE"), ".localhost") {
		app.Use(compress.New(compress.Config{
			Level: compress.LevelBestSpeed,
			// The framed user dump is a STREAMED response whose heartbeat
			// frames must reach the wire as they are written - the LB cuts
			// silent connections at 50s. The compress middleware reads
			// Response().Body(), which drains a stream writer into memory
			// and turns streaming into buffering, so it must never touch
			// this route. (Same reason the Loki middleware skips stream
			// bodies - see misc/lokiMiddleware.go.)
			Next: func(c *fiber.Ctx) bool {
				return skipCompression(c.Path())
			},
		}))
	}

	// Enable CORS - we don't care who uses the API.  Set MaxAge so that OPTIONS preflight requests are cached, which
	// reduces the number of them and hence increases performance.
	app.Use(cors.New(cors.Config{
		MaxAge: 86400,
	}))

	database.InitDatabase()

	// Start embedding store refresh for vector search (every 2 minutes)
	embedding.StartRefresh(2 * time.Minute)

	app.Use(database.NewPingMiddleware(database.Config{}))

	// Add our middleware to check for a valid JWT. Do this after the ping middleware but before routes
	// so that routes can access the authenticated user context.
	app.Use(user.NewAuthMiddleware(user.Config{}))

	// Add Loki logging middleware (async, doesn't block responses).
	// Skip health check, swagger and /clientlog (which logs its own entries).
	app.Use(misc.NewLokiMiddleware(misc.LokiMiddlewareConfig{
		Skip: func(c *fiber.Ctx) bool {
			return misc.SkipRequestLog(c.Path())
		},
		GetUserId: func(c *fiber.Ctx) *uint64 {
			userIdInJWT, _, _ := user.GetJWTFromRequest(c)
			if userIdInJWT > 0 {
				return &userIdInJWT
			}
			return nil
		},
		GetUserRole: func(c *fiber.Ctx) *string {
			// Get role from auth middleware (set in c.Locals by authMiddleware).
			role := c.Locals("userRole")
			if role != nil {
				if roleStr, ok := role.(string); ok {
					return &roleStr
				}
			}
			return nil
		},
	}))

	// Set up swagger routes BEFORE other API routes
	// Handle swagger redirect - redirect exact /swagger path to /swagger/index.html
	app.Get("/swagger", func(c *fiber.Ctx) error {
		return c.Redirect("/swagger/index.html", 302)
	})

	// Serve swagger static files from ./swagger directory
	app.Static("/swagger", "./swagger", fiber.Static{
		Index: "index.html",
	})

	// Set up all other API routes
	router.SetupRoutes(app)

	if len(os.Getenv("FUNCTIONS")) == 0 {
		// We're running standalone.
		//
		// We can signal to stop using SIGINT.
		c := make(chan os.Signal, 1)
		signal.Notify(c, os.Interrupt)

		serverShutdown := make(chan struct{})

		go func() {
			_ = <-c
			fmt.Println("Gracefully shutting down...")
			_ = app.Shutdown()
			// Write out any tracking events still buffered for the journal.
			emailtracking.StopJournal()
			serverShutdown <- struct{}{}
		}()

		app.Listen(":8192")

		<-serverShutdown

		fmt.Println("...exiting")
	} else {
		// We're running in a functions environment.
		fiberLambda = fiberadapter.New(app)

		lambda.Start(Handler)
	}
}

func Handler(ctx context.Context, req events.APIGatewayProxyRequest) (events.APIGatewayProxyResponse, error) {
	// If no name is provided in the HTTP request body, throw an error
	return fiberLambda.ProxyWithContext(ctx, req)
}
