import fs from 'fs'
import { deployAssetBase } from '../build-plugins/netlifyDeployProxy'

const packageJson = fs.readFileSync('./package.json', 'utf8')
const version = JSON.parse(packageJson).version || 0
console.log('Building iznik-modtools', version)

process.env.MT = 'true'

export default defineNuxtConfig({
  ssr: false,
  extends: ['../'],
  // Keep the flat Nuxt 3 layout (see the srcDir note in ../nuxt.config.ts);
  // this layer has its own top-level pages/ etc. so needs its own pin.
  srcDir: '.',
  dir: {
    app: 'app',
  },
  // Explicitly declare @nuxt/image — module registration from parent layers can
  // fail to propagate to the child static build, leaving <NuxtPicture> emitting
  // no <img> tag at all (image silently missing rather than broken).
  modules: ['@nuxt/image'],
  sourcemap: { client: true },
  compatibilityDate: '2026-07-30',
  experimental: {
    // With ssr:false, vite:serverCreated never fires with ctx.isServer=true, so
    // NUXT_VITE_NODE_OPTIONS is never set and all dev requests fail. This flag
    // causes resolveServer(clientServer) to be called immediately instead.
    viteEnvironmentApi: true,
  },

  // Override parent's cdnURL to use same-origin proxy approach.
  // This avoids CORS issues in strict browsers (Firefox with privacy settings).
  // Assets are requested from /netlify/<deploy host>/, which a rule added to _redirects at build
  // time proxies to this deploy (build-plugins/netlifyDeployProxy.js).
  $production: {
    app: {
      cdnURL: deployAssetBase(process.env.DEPLOY_URL),
    },
  },
  css: [
    '@fortawesome/fontawesome-svg-core/styles.css',
    '~/assets/css/global.scss',
  ],
  runtimeConfig: {
    public: {
      VERSION: version,
      BUILD_DATE: new Date().toLocaleString('en-GB'),
      SITE: 'MT',
      // Hardcoded production endpoints. The CircleCI project-level
      // TUS_UPLOADER env var is set to https://tusd.tusdemo.net/files/
      // (the public TUS demo server), which leaks into the modtools APK
      // debug build and breaks image rendering. Until the project env
      // is fixed, override here so the modtools layer always bakes in
      // the right value regardless of build env.
      TUS_UPLOADER: 'https://uploads.ilovefreegle.org:8080',
      IMAGE_DELIVERY: 'https://delivery.ilovefreegle.org',
      SPATIAL_SERVER_URL:
        process.env.SPATIAL_SERVER_URL || 'https://spatial.ilovefreegle.org',
    },
  },
  vite: {
    css: {
      preprocessorOptions: {
        scss: {
          additionalData:
            // Include some CSS in all components.
            // There are some other Bootstrap files we'd like to include, but doing this breaks the colours in a way
            // I don't understand and can't fix.
            '@use "@/assets/css/_color-vars.scss" as *;',
          silenceDeprecations: ['import'],
        },
      },
    },
  },
  postcss: {
    // https://answers.netlify.com/t/javascript-heap-out-of-memory-when-trying-to-build-a-nuxt-app/93138/13
    plugins: {
      cssnano: false, // disable cssnano
      // process.env.NODE_ENV === 'production'
      //  ? { preset: ['default', { discardComments: { removeAll: true } }] }
      //  : false, // disable cssnano when not in production
    },
  },

  // Explicitly declare image providers here so they are reliably included when
  // building this child layer (Nuxt module config from parent layers may not
  // propagate correctly to child static builds).
  image: {
    weserv: {
      provider: 'weserv',
      // Hardcoded — see runtimeConfig note above (CircleCI env leakage).
      baseURL: 'https://uploads.ilovefreegle.org',
      weservURL: 'https://delivery.ilovefreegle.org',
    },
    densities: [1, 2],
    screens: {
      xs: 320,
      sm: 576,
      md: 768,
      lg: 768,
      xl: 768,
      xxl: 768,
      '2xl': 768,
    },
  },

  // Sometimes we need to change the host when doing local testing with browser stack.
  devServer: {
    host: '127.0.0.1',
    port: 3000,
  },
  app: {
    head: {
      // Overrides and inherits ones not set here
      title: 'ModTools',
      script: [
        {
          type: 'text/javascript',
          tagPosition: 'bodyClose',
          async: true,
          innerHTML: `try {
            function loadScript(url, block) {
              if (url && url.length) {
                console.log('Load script:', url);
                var script = document.createElement('script');
                script.defer = true;
                script.type = 'text/javascript';
                script.src = url;
                
                if (block) {
                  // Block loading of this script until CookieYes has been authorised.
                  // It's not clear that this blocking works, but it does no harm to 
                  // ask for it.
                  console.log('Set CookieYes script block', url);
                  script.setAttribute('data-cookieyes', 'cookieyes-advertisement')
                }
                
                document.head.appendChild(script);
              }
            }
            loadScript('https://accounts.google.com/gsi/client')
          } catch (e) {
            console.error('Error initialising google:', e.message);
          }`,
        },
      ],
      meta: [
        // These add to the ones in ../nuxt.config.ts
        { name: 'robots', content: 'noindex' },
        { charset: 'utf-8' },
        { name: 'viewport', content: 'width=device-width, initial-scale=1' },
        { key: 'author', name: 'author', content: 'Freegle+ModTools' },
        { name: 'supported-color-schemes', content: 'light' },
        { name: 'color-scheme', content: 'light' },
        { name: 'facebook-domain-verification', content: '' },
      ],
    },
  },
})
