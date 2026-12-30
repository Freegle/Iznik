#!/bin/bash
# Practise docs/ops/runbooks/database-node-restart-and-rejoin.md on a throwaway cluster, and check that its steps
# still work: after a Percona upgrade, or before changing the page.
#
#   ops/rehearse-db-cluster/rehearse.sh              every case, then tidy up (about 15 minutes)
#   ops/rehearse-db-cluster/rehearse.sh CASE...      just these, and leave the cluster up
#   ops/rehearse-db-cluster/rehearse.sh clean        remove everything it made
#
# Cases: crash cut_short part_emptied reboot_gate arbitrator_stalls arbitrator_gone both_down power_cut
#
# It makes three containers with systemd (two data nodes and the arbitrator) on a network with no way out, so it
# cannot reach anything real. It needs Docker, about 6 GB of disk, and a machine that is not busy: under heavy load a
# node can miss the times allowed here.
set -u
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
IMG=freegle-rehearse-db; NET=freegle-rehearse-db; WORK=${TMPDIR:-/tmp}/freegle-rehearse-db
A=rehearse-db-a; B=rehearse-db-b; G=rehearse-db-arbitrator
declare -A IP=([$A]=10.213.77.11 [$B]=10.213.77.12 [$G]=10.213.77.13)
FAILED=0

say()  { echo; echo "== $*"; }
note() { echo "   $*"; }
on()   { local n=$1; shift; docker exec "$n" bash -c "$*"; }
sql()  { docker exec "$1" mysql -N -e "$2" 2>&1; }
wsrep() { sql "$1" "SHOW STATUS LIKE '$2'" | cut -f2 | cut -c1-60; }
check() { # description, then a command that must succeed
  local what=$1; shift
  if "$@" > /dev/null 2>&1; then echo "   PASS $what"; else echo "   FAIL $what"; FAILED=1; fi
}
within() { # seconds, then a command: succeeds as soon as the command does
  local s=$1 end; shift; end=$((SECONDS + s))
  while [ $SECONDS -lt $end ]; do "$@" > /dev/null 2>&1 && return 0; sleep 1; done; return 1
}
synced()  { [ "$(wsrep "$1" wsrep_local_state_comment)" = Synced ] && [ "$(wsrep "$1" wsrep_cluster_status)" = Primary ]; }
primary() { [ "$(wsrep "$1" wsrep_cluster_status)" = Primary ]; }
members() { [ "$(wsrep "$1" wsrep_cluster_size)" = "$2" ]; }
not()     { ! "$@"; }
stopped() { [ -z "$(on "$1" 'pgrep -x mysqld')" ]; }
same_rows() { local r; r=$(sql $A 'SELECT COUNT(*) FROM t.n'); [ "$r" -gt 0 ] && [ "$r" = "$(sql $B 'SELECT COUNT(*) FROM t.n')" ]; }
healthy() { within "${1:-60}" synced $A && within 60 synced $B && within 60 members $A 3; }
crash()   { on "$1" 'kill -ABRT $(systemctl show -p MainPID --value mysql)'; within 20 stopped "$1"; sleep 2; }
start()   { on "$1" 'systemctl reset-failed mysql 2>/dev/null; systemctl start --no-block mysql'; }
uptime_is() { printf '%s.00 100.00\n' "$2" > "$WORK/uptime-$1"; }

clean() {
  docker container rm -fv $A $B $G > /dev/null 2>&1; docker network rm $NET > /dev/null 2>&1; rm -rf "$WORK"
}

machine() { # one container that boots systemd; its uptime is ours to set, for the five-minute rule
  uptime_is "$1" 100000
  docker run -d --name "$1" --hostname "$1" --network $NET --ip "${IP[$1]}" --cgroupns=private \
    --cap-add SYS_ADMIN --cap-add IPC_LOCK --security-opt apparmor=unconfined --security-opt seccomp=unconfined \
    --tmpfs /run --tmpfs /run/lock -v "$WORK/uptime-$1:/proc/uptime:ro" $IMG > /dev/null
}

settings() { # the cluster settings live has, with a smaller database
  cat > "$WORK/$1.cnf" <<EOF
[mysqld]
datadir=/var/lib/mysql
socket=/var/run/mysqld/mysqld.sock
pid-file=/var/run/mysqld/mysqld.pid
log-error=/var/lib/mysql/$1.log
disable_log_bin
innodb_autoinc_lock_mode=2
innodb_flush_log_at_trx_commit=0
pxc-encrypt-cluster-traffic=OFF
wsrep_provider=/usr/lib/libgalera_smm.so
wsrep_cluster_address=gcomm://${IP[$A]},${IP[$B]},${IP[$G]}
wsrep_cluster_name=rehearsal
wsrep_node_name=$1
wsrep_node_address=${IP[$1]}
wsrep_sst_method=xtrabackup-v2
wsrep_slave_threads=4
wsrep_provider_options="evs.suspect_timeout=PT10S; evs.inactive_timeout=PT25S; evs.auto_evict=0; evs.version=1; gcache.keep_pages_count=4; gcache.size=256M; gcache.recover=yes"
EOF
  docker cp -q "$WORK/$1.cnf" "$1:/etc/mysql/mysql.conf.d/mysqld.cnf"
  on "$1" 'chmod 644 /etc/mysql/mysql.conf.d/mysqld.cnf; find /var/lib/mysql -mindepth 1 -delete'
}

setup() {
  docker container inspect $G > /dev/null 2>&1 && { healthy 5 && return 0; note "an earlier cluster is not healthy; making a new one"; }
  clean; mkdir -p "$WORK"
  say "making the machines"
  docker build -q -t $IMG "$HERE" > /dev/null || { echo "the image did not build"; exit 1; }
  docker network create --internal --subnet 10.213.77.0/24 $NET > /dev/null || exit 1
  machine $A; machine $B; machine $G; sleep 4
  settings $A; settings $B
  printf 'GALERA_NODES="%s:4567 %s:4567"\nGALERA_GROUP="rehearsal"\nGALERA_OPTIONS="evs.suspect_timeout=PT10S;evs.inactive_timeout=PT25S;evs.auto_evict=0"\nWORK_DIR="/var/lib/galera"\n' \
    "${IP[$A]}" "${IP[$B]}" > "$WORK/garb"
  docker cp -q "$WORK/garb" $G:/etc/default/garb; on $G 'chmod 644 /etc/default/garb'
  on $A 'mysqld --initialize-insecure --user=mysql; systemctl start mysql@bootstrap'
  within 60 synced $A || { echo "the first node did not start"; exit 1; }
  sql $A 'CREATE DATABASE t; CREATE TABLE t.n (id INT AUTO_INCREMENT PRIMARY KEY, b LONGBLOB)'
  local i; for i in 1 2 3 4 5 6; do sql $A 'INSERT INTO t.n (b) SELECT REPEAT(MD5(RAND()), 262144) FROM information_schema.columns LIMIT 10'; done
  on $G 'systemctl start garb'; start $B
  within 180 synced $B || { echo "the second node did not join"; exit 1; }
  on $A 'systemctl stop mysql@bootstrap; systemctl start mysql'
  check "three members, both data nodes Synced" healthy
}

case_crash() {
  say "crash: one data node aborts, and is started"
  crash $B; check "it stays down by itself" stopped $B
  start $B; check "Synced again" healthy
}

case_cut_short() {
  say "cut_short: a full copy is cut short, then the node is started with nothing touched"
  on $B 'systemctl stop mysql; find /var/lib/mysql -mindepth 1 -delete'; start $B
  within 120 on $B 'test -e /var/lib/mysql/sst_in_progress && test ! -d /var/lib/mysql/mysql'
  crash $B; check "the marker is there and the mysql folder is not" on $B 'test -e /var/lib/mysql/sst_in_progress && test ! -d /var/lib/mysql/mysql'
  start $B; check "Synced again" within 180 synced $B
}

case_part_emptied() {
  say "part_emptied: no mysql folder and no marker, but other files"
  on $B 'systemctl stop mysql; cd /var/lib/mysql && rm -rf mysql mysql.ibd ibdata1 sst_in_progress'; start $B; sleep 15
  check "the start fails as the page says" on $B 'grep -q "initialize specified but the data directory has files in it" /var/lib/mysql/*.log'
  on $B 'd=/root/left-over; mkdir $d; find /var/lib/mysql -mindepth 1 -maxdepth 1 -exec mv -t $d {} +'; start $B
  check "Synced once everything is moved out" within 180 synced $B; on $B 'rm -rf /root/left-over'
}

case_reboot_gate() {
  say "reboot_gate: position not known, within five minutes of a reboot"
  crash $B; uptime_is $B 60; start $B; sleep 6
  check "a start by hand is refused" stopped $B
  uptime_is $B 400; start $B; check "and works after five minutes" healthy; uptime_is $B 100000
}

case_arbitrator_stalls() {
  say "arbitrator_stalls: one data node is away and the arbitrator stops answering"
  on $B 'systemctl stop mysql'; docker pause $G > /dev/null
  check "the last data node says non-Primary" within 40 not primary $A
  docker unpause $G > /dev/null; check "and is Primary again once the arbitrator is back" within 60 primary $A
  start $B; check "all back" healthy
}

case_arbitrator_gone() {
  say "arbitrator_gone: one data node is away and the arbitrator is not coming back"
  on $B 'systemctl stop mysql'; on $G 'systemctl kill -s KILL garb'; within 40 not primary $A
  sql $A "SET GLOBAL wsrep_provider_options='pc.bootstrap=YES'"
  check "the last data node carries on alone" within 15 synced $A
  check "and takes writes" sql $A 'INSERT INTO t.n (b) VALUES (1)'
  on $G 'systemctl reset-failed garb; systemctl start garb'; start $B; check "all back" healthy
}

position() { on "$1" 'bash /usr/bin/mysql-systemd galera-recovery 2>/dev/null | tail -1 | sed "s/.*://"'; }
case_both_down() {
  say "both_down: MySQL is down on both data nodes, and one has newer data"
  on $B 'systemctl stop mysql'; sql $A 'INSERT INTO t.n (b) VALUES (2), (3)'; sleep 1; crash $A
  local a b; a=$(position $A); b=$(position $B); note "positions: $a and $b"
  check "the page's command shows which is newer" [ "$a" -gt "$b" ]
  on $A 'sed -i "s/^safe_to_bootstrap:.*/safe_to_bootstrap: 1/" /var/lib/mysql/grastate.dat; systemctl reset-failed mysql; systemctl start mysql@bootstrap'
  check "the newer one starts the cluster" within 60 synced $A
  on $G 'systemctl is-active -q garb || systemctl restart garb'; start $B; check "the other joins" within 120 synced $B
  on $A 'systemctl stop mysql@bootstrap; systemctl start mysql'
  check "all back, under the ordinary unit" healthy; check "nothing was lost" same_rows
}

case_power_cut() {
  say "power_cut: all three machines lose power, and MySQL is started on both"
  docker kill $A $B $G > /dev/null; sleep 2; docker start $A $B $G > /dev/null; sleep 5
  on $G 'systemctl start garb'; start $A; start $B
  check "the cluster puts itself back together" healthy 120; check "nothing was lost" same_rows
}

[ "${1:-}" = clean ] && { clean; docker image rm $IMG > /dev/null 2>&1; echo "removed"; exit 0; }
ALL="crash cut_short part_emptied reboot_gate arbitrator_stalls arbitrator_gone both_down power_cut"
for c in "$@"; do declare -F "case_$c" > /dev/null || { echo "no such case: $c. Cases: $ALL"; exit 2; }; done
setup
for c in ${@:-$ALL}; do
  case_$c
  [ $FAILED = 0 ] || { echo; echo "Stopped at $c. The machines are still up: look with 'docker exec -it $B bash'."; exit 1; }
done
echo; echo "Every step worked."
[ $# -gt 0 ] || clean
