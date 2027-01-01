---
last_reviewed: 2027-01-01
owner: Freegle ops
covers:
  - scripts/maintenance/freegle-map-update
  - scripts/maintenance/systemd/freegle-map-update.*
  - scripts/maintenance/freegle-map-file
  - scripts/maintenance/systemd/freegle-map-file.*
  - scripts/maintenance/map-build/**
  - iznik-nuxt3/composables/useMapLayer.js
  - iznik-nuxt3/composables/mapStyle.js
---

# Map data

There are two ways for the site to show a map, and both come from the Docker host:

- **The drawn map.** One file of about 3 GB holds the map's data. The container `map-data`
  hands out pieces of it, and the visitor's browser draws them. See [The drawn map](#the-drawn-map).
- **The picture tiles.** `tile-server` holds OpenStreetMap's data in a database of about 70 GB and
  draws each tile as a picture. The rest of this page, from [Weekly update](#weekly-update), is
  about that.

The site asks the map server which to use, so changing over needs no release of the site or the
app. When there is no answer, or no data, it uses the picture tiles. Both are separate from the road
map that routing uses, which has [its own refresh](automated-host-maintenance.md).

## The drawn map

`https://tiles.ilovefreegle.org/map/current.json` says which file to draw, for example
`{"map":"uk-20261227","maxzoom":15}`. With `{}`, or nothing there, the site uses the picture tiles.

On the Docker host:

```bash
scripts/maintenance/freegle-map-file --check   # what is in use, how old it is, and whether the site can get it
scripts/maintenance/freegle-map-file on        # the site draws the map
scripts/maintenance/freegle-map-file off       # back to the picture tiles
```

Maps follow within ten minutes, in the app too. One that is already on somebody's screen stays as it is
until they open another.

`freegle-map-file.timer` runs the script with nothing after it on Mondays at 02:30 UTC. It makes the
file here, from OpenStreetMap's data for Britain and Ireland:

1. It fetches the newest data from Geofabrik, about 2.7 GB, and checks that it arrived whole.
2. It fetches the coastlines again when they are more than 30 days old. The other things the map is made
   from are kept: the world far off, land cover, letter shapes, and a list of well-known places.
3. A program makes the map from them. It is Protomaps' open source one, kept at one version in
   `scripts/maintenance/map-build/Dockerfile`. The first run builds the program, and so does the first run
   after that file changes.
4. The new map is checked before it is used: that it is whole, goes down to zoom 15, has about as many
   different tiles as the last one, and has ten places from Lerwick to Penzance on it. If anything is wrong the old
   map stays in use. The one before is always kept.

That takes about an hour, half of it fetching, with 6 processors, 10 GB of memory and 20 GB of disk. It may use up
to 12 GB of memory. It gives way to everything else on the host. It does not start when there is too little disk to
spare, and it waits up to two hours for 14 GB of memory to be free. The Cron Jobs tab says when it had to wait.
Between runs it keeps two maps, about 6 GB, in `/var/lib/freegle-map`, and about 2.3 GB of what they are made
from in `/var/lib/freegle-map-build`.

The result is on the SysAdmin Cron Jobs tab as **Map File**. It is red when a new file could not be made,
the one in use is more than three weeks old, or the site cannot get it. It is overdue when the script has
stopped running.

Nothing from Protomaps is needed from week to week. Two things came from them and are only fetched when they
are not here: the program's source, from GitHub, and the land cover, which has not changed since 2024. **Keep
`/var/lib/freegle-map-build/sources/daylight-landcover.gpkg` when the host is rebuilt.**

### Setting it up

1. Make the first file: `scripts/maintenance/freegle-map-file`. Allow an hour, at a quiet time: the first run
   also builds the program and fetches another 2.5 GB. At the end it says "ready, but the site is using the
   picture tiles".
2. Start the container that hands it out: `docker compose up -d map-data`.
3. Put this in the first `server` block of `/etc/nginx/sites-available/maps`, above `location /`, then
   run `nginx -t && systemctl reload nginx`. Any `add_header` in the `server` block itself has to be repeated in
   both, because nginx does not pass those on to a location that has its own:

   ```nginx
   location = /map/current.json {
     alias /var/lib/freegle-map/current.json;
     default_type application/json;
     add_header Access-Control-Allow-Origin * always;
     add_header Cache-Control "public, max-age=300" always;
   }
   location /map/ {
     proxy_pass http://127.0.0.1:8089/;
     proxy_hide_header Access-Control-Allow-Origin;
     proxy_hide_header Cache-Control;
     add_header Access-Control-Allow-Origin * always;
     # The map's name has its date in it, so a tile never changes.
     add_header Cache-Control "public, max-age=31536000, immutable";
   }
   ```

4. Install the timer. Do this again when either file changes, because the host has its own copy:

   ```bash
   cp scripts/maintenance/systemd/freegle-map-file.* /etc/systemd/system/
   systemctl daemon-reload
   systemctl enable --now freegle-map-file.timer
   ```

5. Turn it on when you are ready: `scripts/maintenance/freegle-map-file on`.

### Which map is a page showing?

Look at the corner of the map. A drawn map ends with "OpenStreetMap contributors, ESA". The picture tiles do not mention
ESA.

### When the site keeps to the picture tiles

People see the picture tiles whenever the drawn map cannot be had, so nobody would say that it had failed. Sentry has an
error for each kind of fault, once in a visit, named "Drawn map did not load:" and then:

| Fault | What to look at |
|---|---|
| no answer from the map server | the map server, or the person's own connection. It is asked twice before this is said |
| the map server answered with an error, did not answer with JSON, or named a map we do not understand | `current.json` |
| it took more than 3 seconds | the answer from the map server and the drawing code are fetched together, and both must come in that time. The detail says which was still missing. A few are slow connections, or pages that are busy with adverts |
| the drawing code did not load, or failed | the website's own files, or the browser |
| there was no map data | the map file, and the container `map-data`. It is asked for twice, or waited for 20 seconds, before this is said |
| the map data came but nothing was drawn | the browser: it could not draw on a canvas |

Nothing is reported when the drawn map is switched off, the device is offline, nobody is looking at the page, or the
visitor is a search engine. Nor is the weekly change, when a new map file replaces the one that an open page is using.

If the switch is on and `--check` is happy, the usual cause of "no answer" is an extra header on the request for the map.
The browser then asks the map server for permission first (`OPTIONS`) and gets a 405. Sentry did this until
`tracePropagationTargets` in `iznik-nuxt3/plugins/sentry.client.ts` left out `tiles.ilovefreegle.org`. If the map moves to
another address, leave that one out too.

### How it looks, and what it leaves out

The land cover on zoomed-out maps comes from ESA WorldCover, whose licence asks for a credit. That is the
"ESA" in the corner of the map, with the full words in `NOTICE`.

The style is in `iznik-nuxt3/composables/mapStyle.js`. It follows the colours of the picture tiles. From
zoom 17, which only ModTools goes to, it has bus stops, house numbers, and shops and other places by name,
each with a dot where the picture tiles have a symbol. It names fewer streets than the picture tiles do. There are
no towns or roads abroad when zoomed out, because the data is only of Britain and Ireland.

### Before the tile server is retired

The picture tiles are what people get when the drawn map fails, so keep them until the drawn map has run
for a while. App versions from before the drawn map only know the picture tiles.

## Weekly update

This and the sections after it are about the picture tiles.

`freegle-map-update.timer` runs `scripts/maintenance/freegle-map-update` on Mondays at 01:30
UTC. It applies Geofabrik's daily changes since the last run, and marks the tiles they touch.
Those are drawn again when somebody next looks. The map stays up throughout.

The result is on the SysAdmin Cron Jobs tab as **Map Data Update**:

- **Failed:** an update failed, or the data is more than three weeks old. The map still works.
- **Overdue:** the update has stopped running.

To see how old the data is, run `scripts/maintenance/freegle-map-update --check` on the Docker
host. Running it without `--check` updates the map now.

To install it on the Docker host:

```bash
cp scripts/maintenance/systemd/freegle-map-update.* /etc/systemd/system/
systemctl daemon-reload
systemctl enable --now freegle-map-update.timer
```

If it says an earlier update is still going, look inside the container for `osm2pgsql` and let
it finish. Never run two at once: that can damage the map.

Zoomed-out tiles (zoom 0 to 9) are not redrawn by the update. They change very little.

## Loading a map from scratch

Do this if the data is damaged, or too old to catch up. It takes about an hour and a half, and
needs about 100 GB of disk. Load it into a new pair of volumes beside the old one, so that the
live map is not touched.

1. Download `britain-and-ireland-latest.osm.pbf` and `britain-and-ireland.poly` from
   Geofabrik's Europe page.
2. Run the tile image with the command `import`, those two files at `/data/region.osm.pbf` and
   `/data/region.poly`, and the new volumes at `/data/database` and `/data/tiles`. Limit its
   processors and memory. **Do not set `UPDATES`**: the import then asks for a file Geofabrik
   does not have, and stops. **Do not set `FLAT_NODES`** or another style either: the weekly
   update has to use the same options as the import, and it is written for these.
3. Run it with the command `run` on a port only the host can reach. Set its bookmark, as the
   user `renderer`: `osm2pgsql-replication init -d gis --osm-file <the same file>`.
4. Run `MAP_CONTAINER=<its name> MAINT_CRON_REPORT=0 scripts/maintenance/freegle-map-update` to
   check that it can be updated. Without `MAP_CONTAINER` it updates the live map. Compare some
   places with the live map.
5. Draw the tiles down to zoom 14 in advance with `render_list`. The rest are drawn when
   somebody looks.

## Switching to it

1. Open a PR that names the new volumes in `docker-compose.override.edge.yml`. **Do not merge it
   yet.** Once it is on the host, a reboot or a deploy starts the live server on them.
2. Stop and remove the new map's own container. **Two servers must never use the same database:
   that destroys it.**
3. Merge the PR, pull it on the host, and run `docker compose up -d tile-server`. Maps are blank
   for under a minute.
4. Keep the old volumes for a week. To go back, name them again in the same way.

People's browsers keep tiles for a while, so some see the old map for longer.
