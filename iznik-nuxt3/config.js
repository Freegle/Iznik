const ADS_SMALL_BANNER_SIZES = [[320, 50]]
const ADS_MEDIUM_BANNER_SIZES = [[728, 90]]
const ADS_SQUARISH_SIZES = [[300, 250]]

export function sentryEnvironment(env) {
  if (env.ENVIRONMENT) return env.ENVIRONMENT
  if (env.APP_ENV === 'production') return 'production'
  if (env.APP_ENV) return 'dev'
  if (env.CIRCLECI) return 'ci'
  return env.NODE_ENV === 'production' ? 'production' : 'dev'
}

const CONFIG = {
  IS_MT: process.env.MT === 'true', // For MT set in modtools/nuxt.config.ts
  APP_ENV: process.env.APP_ENV,
  NODE_ENV: process.env.NODE_ENV,

  // Sentry environment. An explicit ENVIRONMENT wins. The app is built on
  // CircleCI, so APP_ENV is read before CIRCLECI: the store builds set
  // APP_ENV=production and the debug builds development or debug. Read the
  // other way round, the app in members' hands reported itself as 'ci'.
  // Otherwise CI builds are 'ci', production builds (nuxt build/generate) are
  // 'production' and the dev server is 'dev'.
  ENVIRONMENT: sentryEnvironment(process.env),
  USE_COOKIES: process.env.USE_COOKIES === 'True', // 'True' or 'False'

  // Go API for all operations.
  APIv2: process.env.IZNIK_API_V2 || 'https://api.ilovefreegle.org/apiv2',

  // Spatial/routing server URL (for /rippling moderator tool).
  SPATIAL_SERVER_URL:
    process.env.SPATIAL_SERVER_URL || 'https://spatial.ilovefreegle.org',

  // AI Support Helper backend (device summary + log analysis). Local dev reaches
  // it via traefik at ai-support-helper.localhost. A deployed build sets
  // AI_SUPPORT_URL to where the (Support/Admin-gated) helper is served. Preferred
  // is a SAME-ORIGIN PATH, e.g. AI_SUPPORT_URL="/aihelper", path-routed to the
  // container in HAProxy (no CORS, no separate domain). The client requests
  // AI_SUPPORT_URL + "/api/device-summary" | "/api/log-analysis", so HAProxy
  // should route "/aihelper/*" to the helper's :3000 and strip the "/aihelper"
  // prefix (Express serves "/api/..."). A full https URL also works. The client
  // refuses to call a *.localhost helper from a non-localhost page (Chrome blocks
  // it as a private-network request), so leaving the local default on a public
  // deploy just disables the tool rather than erroring.
  AI_SUPPORT_URL:
    process.env.AI_SUPPORT_URL || 'http://ai-support-helper.localhost',

  // This is where the user site is.
  USER_SITE: process.env.USER_SITE || 'https://www.ilovefreegle.org',
  USER_DOMAIN: 'ilovefreegle.org',

  MODTOOLS_SITE: 'https://modtools.org',

  // This is where images are served from.
  //
  // Old:
  IMAGE_SITE: 'https://images.ilovefreegle.org',

  // Very new.  Our own uploader, and delivery of those images via a cached use of wsrl.nl.
  TUS_UPLOADER:
    process.env.TUS_UPLOADER || 'https://uploads.ilovefreegle.org:8080',
  IMAGE_DELIVERY:
    process.env.IMAGE_DELIVERY || 'https://delivery.ilovefreegle.org',

  // Source URL the @nuxt/image weserv provider fetches from (passed to weserv
  // as `?url=...`). Defaults to TUS_UPLOADER with `:8080` stripped — the same
  // value the previous hard-coded `.replace(':8080', '')` produced — so when
  // unset Freegle's behaviour is unchanged. Set explicitly when TUS lives on
  // a non-:8080 port (e.g. prefix-routed behind a 443 reverse proxy) so
  // weserv doesn't fetch from a now-wrong URL.
  IMAGE_SRC_URL:
    process.env.IMAGE_SRC_URL ||
    (
      process.env.TUS_UPLOADER || 'https://uploads.ilovefreegle.org:8080'
    ).replace(':8080', ''),

  // OpenStreetMap Tile Server
  OSM_TILE:
    process.env.OSM_TILE ||
    'https://tiles.ilovefreegle.org/tile/{z}/{x}/{y}.png',

  // Says whether the browser should draw the map itself, and from what (composables/useMapLayer.js).
  // Set it to nothing to use the picture tiles above.
  OSM_MAP:
    process.env.OSM_MAP ?? 'https://tiles.ilovefreegle.org/map/current.json',

  // Geocode server
  GEOCODE: process.env.GEOCODE || 'https://geocode.ilovefreegle.org/api',

  // Google keys from scenic-oxygen-849 project accessed from Freegle Geeks.
  GOOGLE_CLIENT_ID:
    '423761283916-1rpa8120tpudgv4nf44cpmlf8slqbf4f.apps.googleusercontent.com',
  GOOGLE_IOS_CLIENT_ID:
    '423761283916-2kavl4pp132cmjormmifomo2r8hhta52.apps.googleusercontent.com',

  FACEBOOK_APPID: '134980666550322',
  FACEBOOK_CLIENTID: 'eb343dff9d3f338007745bdd0c9a6cd5',

  YAHOO_CLIENTID:
    'dj0yJmk9N245WTRqaDd2dnA4JmQ9WVdrOWIzTlZNMU01TjJjbWNHbzlNQS0tJnM9Y29uc3VtZXJzZWNyZXQmc3Y9MCZ4PWRh',

  SENTRY_DSN:
    process.env.SENTRY_DSN ||
    'https://63f870e6c729477ebca4098a0b07fd3a@o118493.ingest.sentry.io/4504083802226688', // nuxt3 (web)

  SENTRY_AUTH_TOKEN: process.env.SENTRY_AUTH_TOKEN,
  SENTRY_STRICT: process.env.SENTRY_STRICT !== 'false', // Default true, set to 'false' for debug builds

  SENTRY_DSN_MT:
    'https://1ab4fc0b56b355f5e794857f8e25d316@o118493.ingest.us.sentry.io/4506712427855872',

  // Cookie banner for this site.
  COOKIEYES: process.env.COOKIEYES || null,
  ISAPP: process.env.IZNIK_NUXT3_IS_APP === 'true',
  MOBILE_VERSION: '3.2.28',

  TRUSTPILOT_LINK: process.env.TRUSTPILOT_LINK || null,

  GOOGLE_ADSENSE_ID: process.env.GOOGLE_ADSENSE_ID,
  GOOGLE_ADSENSE_TEST_MODE: process.env.GOOGLE_ADSENSE_TEST_MODE,
  STRIPE_PUBLISHABLE_KEY: process.env.STRIPE_PUBLISHABLE_KEY,

  // Playwire Ad Config
  PLAYWIRE_PUB_ID: process.env.PLAYWIRE_PUB_ID,
  PLAYWIRE_WEBSITE_ID: process.env.PLAYWIRE_WEBSITE_ID,

  // Inline Prebid + Google Tag init script in app.head.script. Enabled by
  // default — Freegle relies on this for its ad auction. Set
  // ADS_SCRIPT_ENABLED=false to omit the ~5 kB inline script (and stop
  // identifying the page to ad brokers) for builds that don't render ads
  // (modtools, layered re-skins, embedded views).
  ADS_SCRIPT_ENABLED: process.env.ADS_SCRIPT_ENABLED !== 'false',

  AD_PREBID_CONFIG: [
    {
      code: '/22794232631/freegle_sticky',
      mediaTypes: {
        banner: {
          sizes: ADS_SMALL_BANNER_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753989',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336192',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293691',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_sticky_desktop',
      mediaTypes: {
        banner: {
          sizes: ADS_MEDIUM_BANNER_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753990',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336193',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293692',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_product',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5773059',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336187',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293683',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_productemail',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753984',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336188',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293685',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_myposts_desktop',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753988',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336191',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293689',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_myposts_desktop_right',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5775938',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336198',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293701',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_home_left',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753983',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336186',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293682',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_home',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753982',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336185',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293670',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_chat_app',
      mediaTypes: {
        banner: {
          sizes: ADS_SMALL_BANNER_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753987',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336179',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293688',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_chat_desktop',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753986',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336190',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293687',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_feed_app',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753981',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336154',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293654',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_feed_app_2',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753991',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336180',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293693',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_feed_app_3',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753992',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336181',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293694',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_feed_app_4',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753993',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336182',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293695',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_feed_app_5',
      mediaTypes: {
        banner: {
          sizes: ADS_SQUARISH_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5753994',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32336183',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293696',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/freegle_modal_app',
      mediaTypes: {
        banner: {
          sizes: ADS_SMALL_BANNER_SIZES,
        },
      },
      bids: [
        // {
        //   bidder: 'pubmatic',
        //   params: {
        //     publisherId: '164422',
        //     adSlot: '5893878',
        //   },
        // },
        {
          bidder: 'appnexus',
          params: {
            placementId: '32426827',
          },
        },
        {
          bidder: 'gourmetads',
          params: {
            placementId: '32293696',
          },
        },
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
    {
      code: '/22794232631/appnexus_test',
      mediaTypes: {
        banner: {
          sizes: [
            [600, 500],
            [300, 600],
          ],
        },
      },
      bids: [
        {
          bidder: 'appnexus',
          params: {
            placementId: 13144370,
          },
        },
      ],
    },
    {
      code: '/22794232631/freegle_test4',
      mediaTypes: {
        banner: {
          sizes: ADS_SMALL_BANNER_SIZES,
        },
      },
      bids: [
        {
          bidder: 'mgnipbs',
          params: {},
        },
      ],
    },
  ],
}

export default CONFIG
