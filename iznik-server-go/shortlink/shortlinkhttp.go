package shortlink

import (
	"log"
	"os"
	"regexp"
	"strings"

	"github.com/freegle/iznik-server-go/database"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// RedirectShortlink handles GET /shortlink?name=xxx — the public-facing redirect endpoint.
// This is the Go equivalent of the legacy V1 PHP shortlink handler.
//
// If the name matches a shortlink, it 302-redirects to the resolved URL.
// If no match or no name, it redirects to the user site.
//
// @Summary Redirect shortlink
// @Tags shortlink
// @Param name query string false "Shortlink name"
// @Success 302
// @Router /shortlink [get]
func RedirectShortlink(c *fiber.Ctx) error {
	name := shortlinkName(c.Query("name"))

	userSite := os.Getenv("USER_SITE")
	if userSite == "" {
		userSite = "www.ilovefreegle.org"
	}

	defaultURL := "https://" + userSite

	if name == "" {
		log.Printf("[Shortlink] No name parameter, redirecting to %s", defaultURL)
		return c.Redirect(defaultURL, fiber.StatusFound)
	}

	db := database.DBConn

	// Look up the shortlink by name.
	var s Shortlink
	db.Table("shortlinks").Where("name LIKE ?", exactLike(name)).Scan(&s)

	if s.ID == 0 {
		log.Printf("[Shortlink] Name '%s' not found, redirecting to %s", name, defaultURL)
		return c.Redirect(defaultURL, fiber.StatusFound)
	}

	// Resolve the URL the same way as the API handler.
	resolveShortlinkURL(&s, userSite)

	var redirectURL string
	if s.Url != nil && *s.Url != "" {
		redirectURL = *s.Url
	} else {
		redirectURL = defaultURL
	}

	// Record the click.
	db.Table("shortlinks").Where("id = ?", s.ID).Update("clicks", gorm.Expr("clicks + 1"))
	db.Table("shortlink_clicks").Create(map[string]interface{}{"shortlinkid": s.ID})

	log.Printf("[Shortlink] Redirecting '%s' (id=%d) to %s", name, s.ID, redirectURL)
	return c.Redirect(redirectURL, fiber.StatusFound)
}

// shortlinkName is the shortlink's own name from the request. freegle.in/<name> reaches here
// through the load balancer, which rewrites the path to /shortlink?name=<name> and keeps the
// visitor's own query after it. Facebook adds ?fbclid=... to every link tapped in its app, so
// the name arrived as "<name>?fbclid=..." and matched nothing, sending people to the home page
// instead of their community. Anything after a ?, & or #, a trailing slash and spaces are not
// part of the name.
func shortlinkName(raw string) string {
	if i := strings.IndexAny(raw, "?&#"); i >= 0 {
		raw = raw[:i]
	}
	return strings.TrimSpace(strings.TrimRight(strings.TrimSpace(raw), "/"))
}

// exactLike makes a name safe to compare with LIKE, so it matches only a shortlink of that name
// (in any case, as before). Without it a % or _ typed into a link matched other shortlinks.
func exactLike(name string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(name)
}

// validNewName is what a new shortlink name may contain: anything else (a space, ?, &, #, /, %)
// cannot be reached reliably as freegle.in/<name>, because it is cut off or changed on the way.
var validNewName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
