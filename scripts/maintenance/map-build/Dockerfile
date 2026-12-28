# Makes the map file from OpenStreetMap's data. scripts/maintenance/freegle-map-file builds and runs this.
#
# The program is Protomaps' basemap builder (BSD-3-Clause), which runs on Planetiler (Apache-2.0). It is kept
# at one version, because iznik-nuxt3/composables/mapStyle.js draws the layers and kinds that it writes.
# When changing it, look at the map before using it.
FROM maven:3-eclipse-temurin-22-alpine@sha256:3daf4d046516f5bf480a653de22feb44f33aebc7d634b24980de348203eb57b5 AS build
RUN apk add --no-cache git
WORKDIR /src
# Version 4.15.2, 11 September 2026.
RUN git init -q . \
 && git fetch -q --depth 1 https://github.com/protomaps/basemaps.git 42ffaaa4a85a41bfcb23e43cc0f5b492a5eca123 \
 && git checkout -q FETCH_HEAD \
 && cd tiles && mvn -q -B clean package -DskipTests

FROM eclipse-temurin:22-jre-alpine@sha256:d8ac5f15b7dc0a91bdfb89422f900383469e5de12dcce3949f145d713f455b34
WORKDIR /tiles
COPY --from=build /src/tiles/target/protomaps-basemap-HEAD-with-deps.jar /tiles/map-build.jar
COPY --from=build /src/LICENSE.md /src/LICENSE_DATA.md /tiles/
ENTRYPOINT ["java", "-Xmx8g", "-jar", "/tiles/map-build.jar"]
