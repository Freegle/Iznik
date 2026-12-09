# Candidate: rehearse server maintenance and deploys against a simulated estate

Status: draft
Last reviewed: 2026-12-09

## Goal

The maintenance tool (`scripts/maintenance/freegle-maint` and its `lib/`) and the deploy script
(`scripts/deploy-prod.sh`) run whole, with no change to them, against containers that stand in for
the machines. The containers are the load balancer, the two data nodes and the arbitrator (a real
three-member cluster), the batch host, the mail relay and the routing hosts. Faults are injected on
purpose.

Each of the seven script fixes listed below is a scenario, and every gate in the maintenance
runbook has a scenario. The two road map features (`08595e21b0`, `9f8ba133c3`) are covered by the
reach scenarios. Issue #2058 (the deploy script starts the router outside its memory unit) is one
scenario and one fix.

An optional last track puts the host config kept under `ops/hosts` on an Ubuntu 24.04 image,
checks each file with its own tool, and restarts and rejoins a three-node cluster there. The rig is
for whoever patches the servers. Nothing touches production, and the upgrade of the real machines
is not part of it.

## Why it qualifies

- Token-heavy because: about 3,000 lines of shell (counted below) must be driven through six
  machine kinds with simulated systemd, monit, HAProxy, postfix and Galera, then one scenario for
  each of seven fixes and each of the nine gate bullets in the runbook's "The gates" section,
  with each refusal condition inside a bullet as a case of it, is built and debugged, which is
  weeks of shell and container work.
- Unattended because: it needs only local containers and the second machine once the fault list
  is fixed, and the list is the seven past fixes plus the runbook gates; the outside steps (orb
  publish, a timer on the second machine) are listed under prerequisites and none blocks task 1.
- Worth it because: every maintenance slot reboots a real machine and the load balancer has no
  standby, so each bug found on the real estate has cost an outage or a stuck node. Examples are
  #2044, which stopped a data node out of the cluster, and #2099 and #2109, which blocked later
  slots. Weak spot: the rig cannot reproduce a real reboot, host uptime or socket-started ssh, so
  some of those fixes cannot be shown failing (see Acceptance), and the value is lower for them.

## What exists today

Counts are `wc -l` on the files named, in this checkout.

- `scripts/maintenance/freegle-maint` - the command, 226 lines. It sources the eight files in
  `lib/` and picks one by slot (`profile_of`, line 50 on).
- `scripts/maintenance/lib/` - 2,337 lines in all: `common.sh` 693, `reach.sh` 499, `db-node.sh`
  486, `batch.sh` 198, `mail-host.sh` 142, `docker-host.sh` 141, `lb.sh` 92, `arbitrator.sh` 86.
  The whole tool is 2,563 lines; with `deploy-prod.sh` (479) it is 3,042.
- `scripts/maintenance/lib/common.sh:116-124` - `rq`, the one function that reaches a machine: it
  runs `ssh $MAINT_SSH_OPTS "$h" "$*"` at line 122, or `bash -c` for the host `local`. `act`
  (line 127) calls it, and prints only in a dry run. Not the only door: `lib/reach.sh` lines 92,
  304 and 307 call `ssh` directly (a database stream, two `rsync -e 'ssh ...'`). A fake `ssh`
  first in `PATH` therefore covers the tool better than replacing `rq`.
- `scripts/deploy-prod.sh:59-60,147` - `SSH` and `SSH_OPTS` are settable (`DEPLOY_SSH`), and `rsh`
  calls `$SSH $SSH_OPTS`. `deploy_routing` (line 252) unmonitors the router, kills it and starts it
  with `nohup ./iznik-routing-go` (line 269). That is #2058.
- `ops/hosts/monit/db-node/conf.d/routing.conf:8` - db2's monit start program uses
  `systemd-run --unit=iznik-routing-go --property=MemoryMin=4G`. The deploy's `nohup` start skips it.
- `scripts/maintenance/lib/db-node.sh:316` - the rejoin retry reads `/proc/uptime` on the node and
  waits for 330 seconds. A container reports the host's uptime, so the #2044 gate cannot be
  exercised as it is in a container.
- Tests of any of this: none found. A search of the repo for `freegle-maint` and `deploy-prod`
  finds the scripts, the runbooks, and PHP and Go tests of the ModTools Cron Jobs rows only
  (for example `iznik-batch/tests/Feature/Cron/RecordCommandTest.php`). Nothing runs the tool.
- `docs/ops/runbooks/automated-host-maintenance.md` - the procedure. Its "The gates" section has
  nine bullets (three general, then data node, arbitrator, load balancer, Docker host, mail relay,
  any machine), each with several refusal conditions. Slots: db, arbitrator, lb, docker, mail,
  reach. Its front matter has `covers: scripts/maintenance/**`.
- `docs/ops/runbooks/database-node-restart-and-rejoin.md` - the data node procedure. Its front
  matter has `last_reviewed` and `owner` only, with no `covers:`, so the freshness check does not
  protect it.
- Fixes to the script since 2026-11-01 (`git log --oneline -- scripts/maintenance`, then each PR
  read with `gh pr view`), each found on a real procedure:
  - #2044 (`055c8203e7`): retry a failed rejoin only once the node has been up 330 seconds.
  - #2075 (`9a2536d518`): the road map switch forces the container to recreate. It also touches
    config.
  - #2080 (`ee62f170f6`): monit never starts a data node's API after a reboot (`onreboot nostart`).
  - #2094 (`fe5437ca9f`): wait for the monit daemon to answer before `monit monitor`.
  - #2099 (`277211b8c6`): a socket-started service (ssh on 24.04) counts as back after a reboot.
  - #2109 (`6ad3e7a386`): leave `freegle-maint` units out of the pre-reboot service list. Its body
    says the scripts have no test suite.
  - #2113 (`c8ee66e6d1`): start spatial, routing and API on a data node before monit watches them.
    It also touches config.
  - Not in the seven: #2082 (monit start delay on the relay, load balancer and Docker host) is
    config only. #2117 (batch job times) already has a PHP test (`BackupDrainWindowTest`).
  - #2044, #2080 and #2109 bodies each say there was no automated test for the change.
- `ops/hosts/` - 51 files (`find ops/hosts -type f`), of which 3 are markdown (`README.md`,
  `SERVICES.md`, `mail-host/postfix/warm-instance/README.md`), so 48 are config or scripts: 27 under `monit/` (19
  checks, 4 `monitrc.settings`, 4 helper scripts), `haproxy/haproxy.cfg.template`,
  `db-node/mysql/my.cnf.template`, and 19 under `mail-host/` (postfix files and scripts, 3 cron
  files, 1 sudoers file). The split was counted by listing the files by directory. Its `README.md`
  says it is "a record, not a deployment mechanism". Nothing in the repo checks any of it.
- The two `nginx` files under `ops/hosts` (`monit/db-node/conf.d/nginx.conf`,
  `monit/batch-host/conf.d/nginx`) are monit check files. There is no nginx server config there.
- The `.template` files (`haproxy.cfg.template`, `my.cnf.template`, the postfix `main.cf.template`
  and `master.cf.template`) carry placeholders, so each needs rendering before its own tool can
  check it.
- `ops/hosts/db-node/mysql/my.cnf.template:163-170` - Galera settings (`libgalera_smm.so`,
  `xtrabackup-v2`). `docker-compose.yml:69` runs `percona:8.0.43-34` for local dev, which is a
  single server, not a cluster image. Whether a cluster image is available to CI: unknown.
- `.circleci/` - holds `config.yml`, `continue-config.yml` and the orb. Whether a job can run
  containers with systemd: unknown, not opened.

## Decisions settled

- **Test the unchanged tool through a fake `ssh` on `PATH`, plus `DEPLOY_SSH` for the deploy
  script.** `rq` is not the only door (reach.sh calls `ssh` directly), and an unchanged tool is
  the one that runs in production. Builder's choice: it changes no behaviour.
- **Each past fix gets a scenario that is shown to fail with that fix reverted, or the PR says in
  one line why the rig cannot.** Edward, 2026-11-12: "a finding with no failing test is unfinished
  work". Edward, 2026-11-28: "You shouldn't be making fixes without tests." Some fixes depend on a
  real reboot, host uptime or socket-started ssh, which a container cannot show.
- **Machines that run services use systemd containers (monit, mysql, haproxy, postfix); the
  kernel and the reboot are stubbed by restarting the container.** Builder's choice that changes
  no behaviour: the fixes above are about unit and monit behaviour, which a stub would hide.
- **The first task uses plain containers or the fake `ssh` only, run locally and on the second
  machine.** The first task must need nothing from outside. Any CI job comes later and
  is not needed to pass task 1.
- **If no cluster image or no privileged CI is available, the rig runs only on the second machine,
  the per-push CI job is dropped, and task 2 ships the data-node slot with a two-container stub
  instead of a cluster.** Builder's contingency: it changes no behaviour in production and keeps
  the scope of each PR fixed.
- **The #2058 scenario is written first. The fix (`monit start iznik-routing-go`, as issue #2058
  proposes) goes in the same PR as the last commit and is listed under "Needs a decision".**
  Edward, 2026-11-28, on keeping behaviour changes apart from safe ones. The fix changes how a
  production deploy starts the router, so Edward decides it at review.
- **No production address, key or host name in the rig.** `.claude/rules/conventions.md` (never
  keys or secrets in a pull request); the simulated estate uses made-up names.
- **The 24.04 track is the config check and the cluster restart only, and it is optional.** The
  upgrade of the real machines needs the machines and Edward and is not unattended.

## Open questions for Edward

- Where does the full run happen? Recommended: nightly and on request on the second machine,
  with a small stubbed run on every push in CI only if CI allows it (a stub node for the data
  nodes, no real cluster). There is one CI runner, and a real three-node cluster with systemd
  containers is slow and shares that runner with every other suite; the second machine has 12
  cores and is already the place for long background runs (Edward, standing note 2026-11-22).
- Is a recurring nightly job on the second machine allowed? Recommended: yes, one job, off by
  default in CI, because the 2026-11-22 note covers long background runs but not a standing
  schedule.

## External prerequisites

- [ ] A cluster server image (Percona XtraDB Cluster 8.0 or equivalent) reachable by the second
  machine, and by CI if a CI job is wanted. Builder checks first; no person needed if it is public.
  The Ubuntu 24.04 base image is public too.
- [x] The second machine for the nightly run: Edward's standing permission of 2026-11-22.. A recurring job is the second open question.
- [ ] A CI runner setting that allows systemd containers (privileged or equivalent). Unknown until
  a CI job is tried in task 2; if refused, see the contingency under Decisions settled.
- [ ] Orb publish (Edward or the token holder) for any `.circleci` change.
- [ ] A cron or timer on the second machine for the nightly run (Edward, once).

## Tasks

| # | Task | Depends on | Parallel track | Touches |
|---|------|-----------|----------------|---------|
| 1 | The rig: fake `ssh`, plain and systemd containers, fault injection, the load balancer, arbitrator and Docker-host slots, general gates, scenarios for #2094, #2099 and #2109 and the gates of those slots; run locally and on the second machine | - | A | scripts/maintenance |
| 2 | Data-node slot on a real three-member cluster, scenarios for #2044, #2080 and #2113 and the data-node gates, the nightly job; last, an optional per-push stubbed CI job and orb | 1 | B | scripts/maintenance, docs, .circleci, orb |
| 3 | `deploy-prod.sh`, the reach and mail slots with their gates, scenarios for #2075 and the road map features; #2058 scenario then fix as the last two commits | 1 | C | scripts/deploy-prod.sh, scripts/maintenance |
| 4 | Optional: Ubuntu 24.04 image, config checks over `ops/hosts`, three-node restart and rejoin | 1, 2 | D | ops/hosts, scripts/maintenance |

## Acceptance

- For each of the seven fixes the PR either shows the scenario failing with the fix reverted and
  passing with it, or says in one line why the rig cannot reproduce it (for example a real reboot
  or the host uptime). A fix marked cannot-reproduce is listed in the PR body.
- Each bullet of "The gates" in the runbook has a scenario in which the run is refused and
  changes nothing, and each refusal condition inside a bullet is a case of it.
- A failure after the drain leaves the lock held as FAILED with a ledger, in a scenario, as the
  runbook says.
- #2058: a routing deploy leaves the router running inside its own unit with the memory setting,
  and the scenario fails on the current script.
- Task 4: `monit -t` passes on each monit directory. `haproxy -c` and `postfix check` pass on the
  templates after the placeholders are filled with made-up values. `mysqld --validate-config`
  passes on the `my.cnf` template. Files with no such tool are listed.
- Task 4: a three-node cluster restarts and rejoins on the 24.04 image.
- The PR states what the rig cannot show (kernel, real reboot, boot order, host uptime, the
  five-minute reboot gate in the real mysql wrapper), so a pass is not read as more than it is.

## Review burden

- PRs: 3, plus an optional fourth (task 4). Each carries a one-page scenario table (name, fix
  reverted: fails, fix in place: passes, or cannot-reproduce with the reason). PR 3 also carries a
  "Needs a decision" list for the #2058 fix. PR 4 carries the check output for `ops/hosts`.
- Each UI PR carries: not applicable, no UI.
- Each migration PR carries: not applicable, no migration.
- Docs page(s) to add or update, with `covers:`: `docs/ops/runbooks/automated-host-maintenance.md`
  (already covers `scripts/maintenance/**`) gets a section on running the rehearsal.
  `docs/ops/runbooks/database-node-restart-and-rejoin.md` has no `covers:`; PR 2 adds one for the
  data-node library and updates the page if a scenario changes a step.

## Out of scope

- Upgrading any real machine to Ubuntu 24.04.
- Any command against production, or any scenario that needs a production host name.
- Changing `freegle-maint` behaviour, except the #2058 deploy fix and what a scenario proves wrong.
- The batch job times of #2117 (they have their own PHP test) and the config-only #2082.
- Reproducing a real kernel reboot.

## Related plans

- `plans/token-burn/routing-memory.md` - linked: it records #2058 as a measuring caveat; this
  candidate owns the fix.
- `docs/ops/runbooks/automated-host-maintenance.md` - linked: the gates are the scenario list.
