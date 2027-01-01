# A stand-in for one of the database machines: the same Ubuntu, Percona packages and systemd units.
# When live is upgraded, change PXC to match (`dpkg -l | grep percona-xtradb-cluster-server` on a data node).
FROM ubuntu:22.04
ARG PXC=1:8.0.46-38-1.jammy
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
      systemd systemd-sysv ca-certificates curl gnupg lsb-release procps iproute2 socat \
  && curl -fsSL -o /tmp/release.deb https://repo.percona.com/apt/percona-release_latest.jammy_all.deb \
  && apt-get install -y /tmp/release.deb && percona-release setup -y pxc80 && apt-get update \
  && DEBIAN_FRONTEND=noninteractive apt-get install -y percona-xtradb-cluster=$PXC percona-xtradb-cluster-garbd=$PXC
RUN systemctl disable mysql garb percona-telemetry-agent 2>/dev/null; \
    systemctl mask systemd-udevd systemd-resolved systemd-networkd systemd-logind getty.target
CMD ["/bin/bash", "-c", "mount -o remount,rw /sys/fs/cgroup; exec /sbin/init"]
