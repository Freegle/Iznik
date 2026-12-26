---
last_reviewed: 2026-12-26
owner: Freegle ops
covers:
  - scripts/maintenance/freegle-map-update
  - scripts/maintenance/systemd/freegle-map-update.*
---

# Map data

The maps on the site come from our own tile server (`tile-server`, on the Docker host). It
holds OpenStreetMap's data for Britain and Ireland in a database, and draws each tile from
that. This is separate from the road map that routing uses, which has
[its own refresh](automated-host-maintenance.md).

## Weekly update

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
