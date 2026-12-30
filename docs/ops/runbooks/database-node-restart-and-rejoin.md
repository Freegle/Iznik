---
last_reviewed: 2026-12-30
owner: Freegle dev team
---

# Restarting a database node, and rejoining it to the cluster

The database is a Percona XtraDB Cluster (Galera) of two data nodes and an arbitrator. Each
data node keeps its own copy of the data and rejoins the other after a restart by itself. The
arbitrator (`garbd`, on the third machine) holds no data and only votes, so one data node can
be down without the cluster losing quorum. The arbitrator runs on a small machine, and
its `GALERA_OPTIONS` in `/etc/default/garb` carry the same `evs.suspect_timeout` and
`evs.inactive_timeout` as the data nodes' `wsrep_provider_options`, so a short stall there does not
evict it and drop the cluster to non-primary. Keep the two matched when either changes. The service wrapper that
systemd runs, `/usr/bin/mysql-systemd`, does the position recovery and the state transfer
for you. Almost every manual step beyond `systemctl stop` and `systemctl start` makes the
rejoin slower, not faster.

**Something is down now?**

| What you see | Go to |
|---|---|
| MySQL is down on one data node | [A node that crashed or was killed](#a-node-that-crashed-or-was-killed) |
| One data node is away and the other says `non-Primary` | [The node that is left is not Primary](#the-node-that-is-left-is-not-primary) |
| MySQL is down on both data nodes, or stuck starting | [The whole cluster is down](#the-whole-cluster-is-down) |
| Nothing is wrong, and you are about to stop a node | [Planned reboot](#planned-reboot-of-one-node), or [Cycling a data node](#cycling-a-data-node-and-both-in-turn) |

Those three recovery sections were rehearsed on 30 December 2026 on a throwaway copy of the cluster: two data
nodes and an arbitrator with the same Percona packages, systemd units and cluster settings. The first of them had been
used for real that afternoon. To practise them, or to check them after a Percona upgrade or before changing this page, run
[`ops/rehearse-db-cluster/rehearse.sh`](../../../ops/rehearse-db-cluster/rehearse.sh). It takes about 15 minutes on your
own machine and cannot reach anything real.

## What carries on while a data node is away

**The read node** (the load balancer's backup) can go without members noticing, and nothing has to be
moved by hand. The load balancer already sends members to the write node. The batch and the API both read from
the write node when the read node does not answer; the batch says so in its log each time:
"read-replica unavailable, falling back to write host". On 30 December 2026 the read node was away for
15 minutes. No API request failed, and mail and chats carried on. Two things do depend on it: the AI support helper
reads its database directly, so its lookups fail until it is back, and the nightly backup is taken from it at 04:00, so if it
is away then there is no backup that night.

**The write node** is different. Every API and the batch have one write host in their settings, and nothing
moves writes to the other node by itself, so while it is down everything that writes fails. If it only
needs starting again, start it: that takes a few minutes. If it needs a full copy, move the writes to the other
node first (step 2 of [Cycling a data node](#cycling-a-data-node-and-both-in-turn)).

Whichever node is away, the other one is now the only complete copy of the database, and it needs the arbitrator's vote to
keep running. Restart nothing on it. If the arbitrator has to be restarted, do it cleanly (`systemctl restart garb`):
the data node carries on through that, but not through a `kill -9` or a machine that stops answering.

## How a node rejoins

- **A clean stop** (`systemctl stop mysql`) writes the node's position to
  `/var/lib/mysql/grastate.dat` as a `seqno`. On the next start the wrapper reads it and
  passes it to `mysqld`; nothing else is needed.
- **A node started by hand** (`mysqld --wsrep-new-cluster ...` from a shell rather than through
  `mysql@bootstrap`) is outside systemd: `systemctl is-active mysql` says failed while it serves,
  `systemctl stop mysql` does nothing to it, and monit's stop program (`service mysql stop`)
  does not know about it either. Stop it with `mysqladmin shutdown`, which is the same clean
  stop and writes the position, and start it again with `systemctl start mysql` so it is back
  under the unit. Do this at the first quiet moment after a hand bootstrap; a node left this way
  is unmanaged until someone notices.
- **A kill or a crash** leaves `seqno: -1`. On the next start the wrapper runs
  `mysqld --wsrep-recover` first, which reads the position out of InnoDB's redo log. This
  takes a minute or two and is normal; it is the recovery `mysqld` you see in `ps` before the
  real one.
- **The catch-up** is IST (incremental) if a donor's write-set cache still holds everything
  written since the node's position, otherwise SST (a full copy with xtrabackup, streamed from
  a donor). IST takes seconds to minutes. SST takes 10 to 18 minutes for this database,
  desyncs the donor for the duration, and leaves the joiner refusing connections until it has
  finished. Both are automatic; the donor decides. The donor goes on serving meanwhile, and shows
  `Donor/Desynced` in place of `Synced` until it has finished sending.
- **The write-set cache** (`gcache.size`) is what makes IST possible. At the cluster's average
  write rate of about 150 KB/s, 2 GB covers about 3.5 hours; a bulk job can turn it over in
  minutes. A node that was down for longer than the cache covers gets an SST. Raising the
  cache is the way to make reboots cheap, and is why the hosting plan sets it to 16 GB.

## What the wrapper refuses, and why

`mysql-systemd` has two deliberate safety gates. Both produce a failed unit with a one-line
message in `journalctl -u mysql`, and neither is fixed by touching files.

- **Within 5 minutes of a reboot**, if `grastate.dat` is missing or holds `seqno: -1`, the
  service will not start: "Node has been rebooted, ... mysql service has not
  been started automatically" or "grastate.dat is missing after reboot". Percona's reason is
  that a node which does not know its position must not be started into a cluster that
  may itself be recovering. The message says "automatically", but a start by hand is refused as
  well. Wait until the machine has been up for 5 minutes, then `systemctl start mysql`; that start
  goes ahead and runs `--wsrep-recover`. A node that was stopped cleanly knows its position and is
  not held up.
- **While `mysql@bootstrap.service` is active**, `systemctl start mysql` is refused:
  "PXC is in bootstrap mode. To switch to normal operation, first stop the
  mysql@bootstrap.service then start the mysql service."

Two other messages are symptoms, not causes, and need no action: "Stale PID file" and "mysql
pid file empty or not readable" mean `mysqld` was killed rather than stopped, and the wrapper
found the pid file it left behind. The next start overwrites it.

A half-finished SST is also handled by the wrapper. The joiner leaves a `sst_in_progress`
marker in the data directory. When the next start finds the marker and no `mysql/` folder, it clears the
directory, makes a fresh empty instance with `mysqld --initialize`, and joins, which brings a new full
copy. So start it again and leave the files alone. The marker matters: without it, a start in a
half-emptied directory fails (see [the table below](#a-node-that-crashed-or-was-killed)).

## Planned reboot of one node

1. On the load-balancer side nothing is needed: HAProxy sends API traffic to one active
   node with the others as backups, and Galera routes around a missing node.
2. Drain the API on the node first, so clients are not stuck to a node that is about to go
   (`monit stop iznik-server-go`, or follow the deploy drain in the developer docs).
3. `systemctl stop mysql`. Wait for it to return; a busy node can take a minute or two to
   flush. Do not `kill -9` it.
4. Reboot.
5. On boot, `mysql.service` starts by itself because `grastate.dat` holds a real `seqno`.
   Watch it with `journalctl -fu mysql` and `tail -f /var/lib/mysql/<host>.log`. You will see
   "Check if state gap can be serviced using IST" and then either an IST or "Proceeding with
   SST". Until "ready for connections" appears, `mysql` cannot connect; that is the transfer
   in progress, not a hang.
6. Confirm with `mysql -e "SHOW STATUS LIKE 'wsrep_local_state_comment'"` (Synced) and
   `wsrep_cluster_size`, then `systemctl start monit`. Then `monit start iznik-spatial-go` and
   `monit start iznik-routing-go`: the spatial check is `onreboot nostart`, and monit leaves a
   routing server that is down alone for 15 minutes.
7. Once the routing server answers `/health` and its internal route, `monit start
   iznik-server-go`. The API's check is `onreboot nostart`, so monit never starts it after a
   reboot on its own: an API that comes up before routing fails every reach question, and the
   load balancer sends members to it as soon as it answers.

Monit is deliberately **not** enabled at boot on the data nodes. When it was, it started and
restarted the services it manages against a node that was still resyncing, and made the
rejoin worse. So after a reboot nothing monit manages runs until a person has seen `Synced`
and started monit by hand. The arbitrator machine is the exception: nothing resyncs there,
and `garbd` needs watching from boot, so monit is enabled at boot on it alone.

If the node was down longer than the write-set cache covers, step 5 is an SST and takes 10
to 18 minutes. Let it run. Killing the joiner during an SST is what produces the stale pid
file, the abort loop and the half-copied data directory that then look like a broken node.

## Cycling a data node, and both in turn

The weekly patch-and-reboot of a data node runs this procedure automatically, around the
reboot: see [automated host maintenance](automated-host-maintenance.md). What follows is
the hand version, for a stop and start that is not part of it.

Untested as written: walk it on the read node first, with someone watching. It is the
procedure for a stop and start that is not a reboot: clearing a frozen write-set cache, changing
`gcache.size`, or taking a Percona upgrade. The point of the choreography is that members see
at most a short pause in writes, and nothing on the node is restarted by monit while the
database is away.

**What runs on a data node.** `mysqld`, and under monit the API (`iznik-server-go`), the spatial
server (`iznik-spatial-go`) and the routing server (`iznik-routing-go`); all three talk to the
local database. The load balancer sends API traffic to one active node with the other as backup,
sticky by source address for 30 minutes. The application funnels writes to one node and reads to
the other: the Go API through `MYSQL_HOST` and `MYSQL_HOST_READ` in each node's API `.env`, the
batch through `DB_HOST_IP` and `DB_HOST_READ_IP` on the Docker host, which batch-prod picks up
only when it is recreated ([read/write split](../reference/database-read-write-split.md)).

**Order.** The read node (the load balancer's backup) first, then the write node (the active one).
Wait for the first to be Synced before touching the second. Pick the gap after the backup drain
and before the morning digest, outside the WhatJobs syncs, and tell whoever is on call.

**Per node:**

1. Pre-flight. Both nodes Synced, cluster size 3, `wsrep_flow_control_paused` near zero, the
   other node with free disk and a write-set cache that covers the stop (2 GB is about 3.5
   hours). If the node was started by hand, note it: step 5 differs.
2. Move the application off the node. For the read node, point `MYSQL_HOST_READ` at the other
   node in both API `.env` files and `monit restart iznik-server-go` on each (the restart is
   queued, so wait for the pid to change), then set `DB_HOST_READ_IP` and recreate batch-prod.
   For the write node, the same with `MYSQL_HOST` and `DB_HOST_IP`. Recreating batch-prod while
   `ripple:expand` is running leaves its lock held; clear it afterwards or the job skips until
   the lock expires. For the write node this step is not optional: there is one write host and the load
   balancer carries no MySQL backend, so skipping it means every write fails for as long as the
   database is down. For the read node it can be skipped, because the API and the batch both fall back to
   the write node by themselves ([What carries on](#what-carries-on-while-a-data-node-is-away)).
   Then hold the batch scheduler (`supervisorctl stop laravel-scheduler` in batch-prod) until
   the batch moves back. The other node is about to carry every member request, and the
   recreate has just restarted the digests, which run twelve shards at once. With both on one
   node, its routing server, which shares the CPU, times out and badge counts fail.
3. Drain the API on the node. On the load balancer,
   `echo "@1 set server api_server_backend/<server> state maint" | socat /run/haproxy-master.sock stdio`
   moves everybody to the other node at once and lets requests in progress finish (`@1 show stat` lists the
   server names). Then, on the node, `monit unmonitor iznik-server-go` and
   `killall -SIGQUIT iznik-server-go`. Once its API is back at step 10, `state ready` lets members in again.
   On the active node this sends all API traffic to the backup node, which may have been idle for days. Its
   routing server then has to read its map data from disk, and until it has, Browse counts fail with "reach evaluation
   unavailable": 152 of them in the first seconds on 30 December 2026. Asking its API and routing server about a few dozen
   places round the country first, until the answers take well under a second, brought that to none.
4. Take monit's hands off the rest, one check at a time:
   `for c in iznik-spatial-go iznik-routing-go mysqld mysql mysql_processes; do monit unmonitor $c; done`. Given several
   names in one command, monit acts on the first and says nothing about the others, so MySQL's checks would stay on and
   start it again half way through. The spatial and routing servers can keep running; they log database
   errors for the duration and carry on, the spatial server reopens its indexes and the routing
   server keeps its graph. The routing container on the Docker host also reads reach
   data from the write node, so the batch's ripple expansion pauses while that node is down and
   resumes by itself (Sentry shows "reach evaluation unavailable" from the batch meanwhile); it
   is not member-visible, and repointing that container costs a five-minute graph rebuild each
   way, so for a stop of minutes the pause is the better trade.
5. Stop the database cleanly: `systemctl stop mysql`, or `mysqladmin shutdown` for a node that
   was started by hand. Wait until `pgrep -x mysqld` prints nothing. Never `kill -9`.
6. If the stop is for the cache: delete `galera.cache` and `gcache.page.*` from the data
   directory now, and change `gcache.size` in the configuration first if that is the purpose.
   Nothing else in the data directory is touched.
7. `systemctl start mysql`. Watch `journalctl -fu mysql` and the node's error log for the IST
   and "ready for connections", then confirm `wsrep_local_state_comment` Synced and cluster
   size 3. The node is now under the ordinary unit even if it was hand-started before. If the
   first start ends within seconds with "Receiving IST failed, node restart required: IST started
   with wrong seqno" and the unit failed, the saved position and the bypass handshake disagreed by
   a few seqnos; `systemctl reset-failed mysql` and `systemctl start mysql` again recovers the
   position from InnoDB and the IST then succeeds. One retry, not a wipe.
8. Give the services back, the API last:
   `for c in mysqld mysql mysql_processes iznik-spatial-go iznik-routing-go; do monit monitor $c; done` (one at a time, as
   in step 4), then `monit start iznik-routing-go` (and
   `iznik-spatial-go`) if it is not running. Both are watched only through their ports, so
   monitoring them again does not start them, and monit would not restart routing for 15
   minutes. Wait until the routing server answers `/health` and its internal route (monit's
   15-cycle grace reports a dead routing server as OK) and the spatial server answers
   `/health`, which takes about five minutes while routing builds its graph. Only then
   `monit start iznik-server-go`: the load balancer sends members to the API as soon as it
   answers, and without routing it fails every reach question. Verify by hand rather than by
   monit: the API answers `/api/group` with 200 on its port and keeps the same process for a
   couple of minutes (monit's check can restart it once straight after a start), the API log
   has no panics or "Error 1" lines since the start, and `monit summary` shows every service
   OK and none "Not monitored".
9. Move the batch's writes or reads back (the recreate from step 2, which starts the
   scheduler again), but do not touch the other node's API yet.
10. Give the API on the node back to monit (`monit monitor iznik-server-go`), confirm 200 on
   its port and the boot line naming the right database, and wait for the load balancer to show
   it UP. Only now restart the other node's API to move its writes or reads back: with this
   node's API still drained, that restart leaves the load balancer with no API server for about
   15 seconds, and it answers 503 itself, which no API log shows. Sticky clients drift back over
   the next half hour.

Then the other node, from step 1. A full cycle of both nodes is two short stops of the write
node's duty rather than one, because the roles are swapped across for the second half; keep the
swap if the plan is to leave the roles the other way round, and skip step 9 on the first node.

## A node that crashed or was killed

This usually ends in one command, `systemctl start mysql`. The steps before it take two minutes. They stop that
command from failing, or from being run by monit while you are still looking.

1. **Is it already coming back?** `systemctl status mysql`. If it says "activating", go to step 6. systemd starts it
   again by itself after a `kill -9`, though not after a crash of its own, and monit starts it within a minute of
   finding no `mysqld` running.

2. **Is the other data node all right?** On that node:

   ```
   mysql -e "SHOW STATUS WHERE Variable_name IN ('wsrep_cluster_status','wsrep_cluster_size','wsrep_local_state_comment')"
   ```

   You want Primary, 2 (itself and the arbitrator) and Synced. If it says `non-Primary`, go to
   [the next section](#the-node-that-is-left-is-not-primary) first. 3 and `Donor/Desynced` mean that something on the node that
   is down has already joined and is taking a copy. That is either systemd or monit bringing it back, or
   [a second mysqld](#a-second-mysqld-on-the-node): step 4 tells you which.

3. **Pause monit's checks on the node that is down.** After a crash with no reboot, monit is still running, and two
   of its checks (`mysqld` and `mysql`) can start MySQL while you are looking:

   ```
   for c in mysql mysqld mysql_processes iznik-server-go iznik-routing-go iznik-spatial-go; do monit unmonitor $c; done
   ```

   This only pauses the checks. The servers keep running. Pausing `mysql` pauses the API, routing and spatial checks too,
   because they depend on it. Leave monit alone on the other node.

4. **Is any `mysqld` still running on the node?**

   ```
   systemctl show -p MainPID mysql
   ps -eo pid,ppid,user,lstart,args | grep -E '[m]ysqld|[w]srep_sst'
   ```

   A `mysqld` that is not the MainPID is [a second one](#a-second-mysqld-on-the-node). Deal with it before you start
   the service. The exception is while the unit is "activating": the wrapper then runs one of its own for a minute or two, with
   `--wsrep_recover` or `--initialize` in its command.

5. **Save the error log, look at the data directory, and start it.** Copy `/var/lib/mysql/<host>.log` somewhere outside
   `/var/lib/mysql`. Then `ls -A /var/lib/mysql`:

   | What is there | What to do |
   |---|---|
   | A `mysql/` folder, whatever else is missing | Start it |
   | `sst_in_progress`: a full copy was cut short | Start it. Leave the marker where it is |
   | Neither of those, but other files | Move everything out first. As it is, the start fails: "--initialize specified but the data directory has files in it" |
   | Nothing | Start it |

   To move everything out:

   ```
   du -sh /var/lib/mysql; df -h /
   d=/root/mysql-left-over-$(date +%Y%m%d-%H%M); mkdir $d
   find /var/lib/mysql -mindepth 1 -maxdepth 1 -exec mv -t $d {} +
   ```

   Look at the first line before you move anything. `/root` is on the same disk, so moving files frees no space, and the new copy
   needs about 170 GB. If a cut-short copy has left a lot behind, keep the error log and delete the rest instead, but only
   when the other node says Primary and Synced: it is then the only copy there is.

   To start it:

   ```
   systemctl reset-failed mysql
   systemctl start --no-block mysql
   ```

   Without `--no-block` the command does not come back until the node has caught up. Within 5 minutes of a reboot
   it is refused, so wait. The node takes what it needs from the other one: only the writes it missed if it can, a full
   copy if it cannot.

6. **Watch it** with `tail -f /var/lib/mysql/<host>.log`. "Proceeding with SST" means a full copy, and
   `df -h /var/lib/mysql` shows how far that has got. `mysql` cannot connect until it is over.

7. **When the log says "Synchronized with group, ready for connections"**, run the command from step 2 on both nodes.
   You want Primary, 3 and Synced on each. If the size stays at 2, look at `systemctl status garb` on the
   arbitrator machine.

8. **Give monit its checks back.** Check first that the servers answer:

   ```
   for u in 8192/api/group 8197/health 8194/health; do curl -s -o /dev/null -w "$u %{http_code}\n" http://127.0.0.1:$u; done
   for c in mysql mysqld mysql_processes iznik-spatial-go iznik-routing-go iznik-server-go; do monit monitor $c; done
   ```

   They were only unwatched, not stopped, so nothing restarts. Use `monit start` only for one that did not answer 200, and the
   API last. `monit summary` should then show nothing as "Not monitored".

9. **The next day**, if it took a full copy, check the donor's
   [write-set cache](#the-write-set-cache-after-the-node-has-served-an-sst).

### How long a full copy takes

Measured on 30 December 2026 for 172 GB, with the donor serving members throughout:

| | Time |
|---|---|
| Start command to the copy being requested (it makes a fresh empty instance first) | 14 seconds |
| Copying, at about 16 GB a minute | 10 min 46 s |
| Preparing it and moving it into place | 13 seconds |
| Catching up with what was written meanwhile | 4 seconds |
| **Start command to Synced** | **11 min 17 s** |

### A second mysqld on the node

Never run the `mysqld` program on a data node to look something up. Whatever it is asked to do, it reads the live
configuration, opens and rewrites the running server's write-set cache (`galera.cache`), replaces `gvwstate.dat` with one
owned by root, and tries to join the cluster. On 30 December 2026 `mysqld --verbose --help`, run on the read node to see
which configuration files it reads, brought the real server down nine seconds later. The second one then joined in
its place and asked for a full copy, which emptied the data directory. In the rehearsal the same command did
nothing visible four times and brought the server down the fifth, so a harmless try proves nothing.

**How to tell.** The `ps` in step 4 shows a `mysqld` that is not the service's MainPID, usually owned by root.
monit does not notice, because its check is satisfied by any process with that name.

**What to do.** `kill <pid>`, then `kill -9 <pid>` if it is still there after 15 seconds. It is the one `mysqld` that
it is right to kill: it is not the server, and if it finishes, the files it leaves belong to root. Then:

- See that its helpers went with it: `ps -eo pid,args | grep -E '[w]srep_sst|[s]ocat|[x]bstream'` prints nothing, and
  `ss -ltnp | grep -E ':(3306|4444|4567|4568) '` shows nothing listening. Kill what is left.
- Give back any file it made: `find /var/lib/mysql ! -user mysql -exec chown mysql:mysql {} +`.
- The donor logs a failed transfer and is Synced again within a minute. Wait for that, then carry on from step 5.

## The node that is left is not Primary

With one data node away, the other needs the arbitrator as well. If it cannot reach it for about 15 seconds it says
`non-Primary` and refuses everything, reads included: "WSREP has not yet prepared node for application use".

Within a minute or so monit restarts MySQL on a node in that state. That is deliberate: a node left like that gives
members errors for as long as it lasts, and it is better for it to go down. A node restarted like this cannot start
again by itself, even if the arbitrator is back. So what to do depends on whether MySQL is still running:

- **It is still running.** Start the arbitrator on its own machine: `systemctl restart garb`. The data node is Primary
  again by itself within a minute.

  If the arbitrator is not coming back, you can tell the last node to carry on alone. **First make sure that MySQL is
  down on the other data node, and not just out of reach.** If it is running there, you make two separate clusters, each
  taking writes, and they can never be joined up again. Log in to that machine: `pgrep -x mysqld` must print nothing. If
  you cannot log in to it, power it off in Krystal's control panel first.

  Then run this on the last node. It takes a second, nothing restarts, and the others join it later in the ordinary way.
  monit restarts MySQL here within a minute or so of its going non-Primary; if that happens first, the next section is the
  way back:

  ```
  mysql -e "SET GLOBAL wsrep_provider_options='pc.bootstrap=YES'"
  ```

- **It has gone down, or is stuck starting.** Go to the next section, and start from this node: it has everything.

## The whole cluster is down

For when MySQL is down on both data nodes, or stuck starting on both. Stuck means that the unit still says "activating"
after two minutes, and the log stops at "The server will wait indefinitely to reach PC" or "No node with complete state".

**If all three machines lost power**, look on the arbitrator machine for `/var/lib/galera/gvwstate.dat`. If it is there,
the cluster can put itself back together: once both data nodes have been up for 5 minutes, run
`systemctl start --no-block mysql` on both, and they should be Synced within a minute. The arbitrator only saves that file
when `/etc/default/garb` has `WORK_DIR="/var/lib/galera"`. If the file is missing, or the nodes are stuck, use the steps
below.

**In every other case** two data nodes that went down together do not find each other again by themselves. One of
them has to be told to start the cluster:

1. **Pause monit's checks on both nodes** with the loop in step 3 of
   [the section above](#a-node-that-crashed-or-was-killed), or it will start MySQL while you work. Then **stop MySQL on both**:
   `systemctl stop mysql`. On a stuck node this takes up to 90 seconds. Wait until `pgrep -x mysqld` prints nothing on
   either.
2. **Find the node with the newest data.** On each:

   ```
   bash /usr/bin/mysql-systemd galera-recovery
   ```

   It prints `--wsrep_start_position=<cluster id>:<number>`, whether the node was stopped cleanly or crashed. Take the
   node with the higher number, or the write node if they are equal. Starting from the other one loses the
   writes it does not have. A node that prints a cluster id of all zeros has no data to start from.

   If the two cluster ids are different, the numbers cannot be compared: the nodes have been separate clusters, and each
   may have writes that the other lacks. Start from the one that members were using last. The other's data is replaced
   when it joins, so copy its data directory to another machine first. It is about 170 GB, and will not fit beside the
   original.
3. **Start the cluster from that node only.** Set `safe_to_bootstrap: 1` in its `/var/lib/mysql/grastate.dat`, then:

   ```
   systemctl reset-failed mysql
   systemctl start mysql@bootstrap
   ```

   It is Primary within seconds. If it is the write node, the site works again from here. If it is the read node, everything
   that writes still fails until the other one is back, or until you move the writes (step 2 of
   [Cycling a data node](#cycling-a-data-node-and-both-in-turn)). The 5 minutes after a reboot do not apply to this
   start.
4. **Check the arbitrator**: `systemctl status garb` on its machine. If it stayed up through all this it has joined by
   itself. If it was started while there was no cluster it has given up: `systemctl restart garb`.
5. **Start the other data node**: `systemctl start --no-block mysql`. It joins by IST or SST. This one is refused within
   5 minutes of a reboot.
6. **When both are Synced and the size is 3**, on the node from step 3 run `systemctl stop mysql@bootstrap`, then
   `systemctl start mysql`, so it is running under the ordinary unit again. Until you do,
   `systemctl start mysql` there is refused.
   If the bootstrap was done by hand with `mysqld --wsrep-new-cluster` instead of the unit, this
   step is `mysqladmin shutdown` followed by `systemctl start mysql` (see the hand-started node
   above). Do it only once the other data node is Synced: until then this node is the only one with
   the data.
7. **Give monit its checks back** on both: step 8 of [the crash section](#a-node-that-crashed-or-was-killed).

The rehearsal cuts the power both ways: with that setting the cluster comes back by itself, and without it it does not. The
setting does not help when MySQL crashed on both data nodes while the arbitrator stayed up.

## The write-set cache after the node has served an SST

A node can stop reusing its write-set cache: one buffer in the ring that is never released pins
the ring tail, so every later write-set goes into a 128 MB `gcache.page.NNNNNN` file in the data
directory, and because Galera only ever deletes the oldest page, and only once nothing in it is
live, no page is deleted either, whatever `gcache.keep_pages_count` says. It has been seen on the
write node after an SST and an arbitrator eviction in the same evening. The node keeps serving and stays Synced; the only symptom is
its disk filling at the cluster's write rate, about 12 GB a day, while the other data node's
disk is flat. The current Percona version (8.0.46) does this even though its release notes
list PXC-4495, the known form of the bug, as fixed; report a fresh case to Percona with the
error log.

**Check it the day after any SST**, on the donor:

```
ls /var/lib/mysql/gcache.page.* 2>/dev/null | wc -l
mysql -e "SHOW STATUS LIKE 'wsrep_local_cached_downto'; SHOW STATUS LIKE 'wsrep_last_committed'"
```

run the second command twice a few minutes apart. Healthy: no page files, or a handful that
come and go, and `wsrep_local_cached_downto` moving. Frozen: the same `cached_downto` at every
reading while `last_committed` climbs, and a new page file every 10 to 20 minutes. The error
log shows each one as "Created page ... gcache.page.NNNNNN" and never "Deleted page". The
sharpest sign is in the process: one thread of `mysqld` named `galera_recv-0` with hours of CPU
(`ps -L -p $(pgrep -o -x mysqld) -o cputimes,comm | sort -rn | head` lists the busiest threads, in seconds of
CPU) and one such thread per page file behind it with none. That is the page-removal thread spinning
on a buffer it cannot discard, with every later removal thread waiting on it; it also costs the
node a full core for as long as it runs.

**Cure.** There is no runtime fix. Stop the node cleanly, move `galera.cache` and the oldest
`gcache.page.*` file aside for the bug report (the leaked buffer is in them) and delete the rest,
then start it; it rebuilds an empty cache and rejoins
by IST as long as the other data node's cache still covers the stop (2 GB is about 3.5 hours).
Deleting those two things is the one case where removing files from the data directory is
right; leave everything else. The application funnels writes to one node, so if that node is
the one being restarted, move writes to the other node first. The cycling recipe above gives the
order for the services on the node and for moving writes; it is the only acceptable way.

**Keeping it rare.** The leak needs an SST, so the measures that avoid SSTs avoid it: the
16 GB cache in the hosting plan, clean stops, and never wiping a data directory to make a
slow rejoin go away. A page-file count on the data nodes belongs in the host checks. The leak gives days of
warning, but only to something that is counting.

## Things not to do

- Running the `mysqld` program on a data node while its server is up, `--help` and `--version` included. See [A second
  mysqld](#a-second-mysqld-on-the-node). To see a setting, ask the server (`mysql -e "SHOW VARIABLES LIKE
  '...'"`), read the files in `/etc/mysql`, or run `my_print_defaults mysqld`, which lists what they add up to.
- Restarting MySQL by hand on a node that says `non-Primary`. It cannot start again alone. See [The node that is left
  is not Primary](#the-node-that-is-left-is-not-primary).
- Removing `sst_in_progress`. It tells the wrapper to clear up after a copy that was cut short.
- `killall -9 mysqld` to make a slow stop or a joining node go away. It leaves `seqno: -1`,
  forces a recovery run on the next start, and if the node was mid-SST leaves a partial data
  directory. Under `Restart=on-abort` systemd then starts the recovery `mysqld` itself, and a
  second `kill -9` lands on that.
- `rm -r /var/lib/mysql`. See above: it turns a possible IST into a certain SST and trips the
  reboot gate.
- `touch /var/lib/mysql/grastate.dat`. An empty file gets past the reboot gate only because
  the wrapper's number test fails on an empty value; it does not give the node a position,
  so the result is still a full SST.
- Touching or removing `/var/run/mysqld/mysqld.pid`. The wrapper creates the directory and
  `mysqld` writes the file; the messages about it are describing a kill that already
  happened.
- Starting `mysql.service` on a node that was bootstrapped. Stop `mysql@bootstrap` first.
- Stopping or restarting the last Synced data node. With one data node already down or
  resyncing, that node is the whole primary component; stopping it dissolves the cluster and
  the restart then needs a bootstrap. Wait for the other node to be Synced first.
- Leaving a hand-bootstrapped node outside systemd. See the hand-started node above.

## Where the evidence is

- `journalctl -u mysql` (and `-u mysql@bootstrap`): every start, stop, refusal and abort,
  with times. This survives a data-directory wipe. The error log, `/var/lib/mysql/<host>.log`, survives
  an SST but not a wipe, by hand or by the wrapper after a half-finished SST, so copy it somewhere else
  before you start a node that has crashed.
- `/var/lib/mysql/innobackup.*.log`: the SST logs on both sides, with timestamps at each
  phase; the donor writes `innobackup.backup.log`, the joiner `decompress`, `prepare` and
  `move`.
- `journalctl --list-boots` for reboot times, and `grastate.dat` and `gvwstate.dat` for the
  node's saved position and last primary component.

## Bringing the arbitrator machine back as a full member

db1 runs only the arbitrator. Everything else it used to run is still installed and
configured there, stopped; bringing it back is a matter of resources and order, not of
setting anything up again.

**Still on the machine, unchanged**: Percona with its configuration; the API, spatial and
routing checkouts, binaries and `.env` files; their monit checks in `conf.d`, which monit has
been told to leave alone; the OSM extract and the spatial indexes under `/data`; the log
shipper; its entries in the load balancer, which health-check down. **Removed**: the MySQL
data directory, the reach artefacts under the routing data directory, build caches and old
deploy backups, and 8 GB of swap. **Changed**: `mysql` is masked at boot, `garb` is enabled, monit is enabled at boot on this
machine alone (see the planned-reboot section), the six retired checks carry `mode manual` so
monit never starts them (monit 5.26 and later maps that to `onreboot laststate`, and
`monit status` shows it as `on reboot laststate` under `monitoring mode active`), which the
ModTools host check reads as held on purpose rather than as a warning, and the deploy
script's node list on the Docker host names only the data nodes.

**Before starting anything:**

1. **Disk.** The data directory needs the whole database (about 170 GB in September 2026,
   growing) plus the write-set cache and headroom, so the disk must be at least what the data
   nodes have before Percona starts. If the machine was shrunk, grow the disk first, then
   `growpart /dev/sda 2` and `resize2fs /dev/sda2`; growing is online, only shrinking was not.
2. **Size.** A data node needs the buffer pool RAM and CPU the others have (8 vCPU and 24 GB
   when it was retired). Resize before the state transfer, not after.
3. **Timing.** The state transfer takes 10 to 18 minutes and desyncs the donor, so pick a quiet
   hour outside the backup drain window and tell whoever is on call.

**In this order:**

1. `systemctl stop garb && systemctl disable garb`. The arbitrator and `mysqld` both listen
   on the Galera port. The cluster is two nodes from here until `mysqld` has joined, so do not
   restart db2 or db3 in between.
2. `systemctl unmask mysql && systemctl enable --now mysql`. The empty data directory means an
   SST from a donor; watch `wsrep_local_state_comment` on db1 reach `Synced` and the donor
   return to `Synced`, as above.
3. For every retired check from here on, first delete its `mode manual` line in
   `/etc/monit/conf.d/` (that line is what keeps monit from starting it) and `monit reload`,
   then `monit monitor <name>`. Start with `mysqld`, `mysql` and `mysql_processes` in
   `mysql.conf`.
4. Routing. Rebuild the reach artefacts from the extract it still has:
   `cd /var/www/iznik-routing-go && . ./.env && ./iznik-routing-go reach build`. If the map
   was refreshed on the data nodes since, copy their extract into `/data` first
   ([refreshing the map](../domains-services-and-runbooks.md#refreshing-the-map)). Then
   `monit monitor iznik-routing-go`; monit starts it, and the graph build means `/health`
   answers after about five minutes.
5. Spatial. `monit monitor iznik-spatial-go`. It reopens the indexes under `/data` and
   refreshes them from the local database; an index whose schema moved rebuilds itself.
6. API. `monit monitor iznik-server-go`, then `curl -s http://127.0.0.1:8192/api/group`. Its
   `.env` still points writes and reads at the data nodes, which is right.
7. Deploy. Add `db1-internal` back to `DEPLOY_NODES` in `scripts/deploy-prod.env` on the
   Docker host and run a deploy: the binaries on db1 are frozen at the last deploy before it was
   retired, and the deploy's monit invariant then proves every service is watched again.
8. Load balancer: nothing to do. It never stopped listing db1, and the health checks bring it
   up as a backup on their own.
9. Swap, if wanted: recreate `/swapfile2` at its old 10 GB; the `fstab` entry is unchanged.

**Check**: `wsrep_cluster_size` 3 and `wsrep_cluster_weight` 3 on any node with three
addresses in `wsrep_incoming_addresses`; `monit summary` on db1 all `OK`; the API through the
load balancer still 200.

To go back to arbitrator-only, reverse it: put `mode manual` back on the six checks and
`monit unmonitor` each (not `monit stop`: its stop program calls `service mysql stop`, which a
masked unit refuses, and the check stays monitored), stop and mask `mysql`, empty the data
directory, enable and start `garb`, and take db1 out of the deploy node list.
