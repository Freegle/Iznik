<?php

// Jobs on the SysAdmin Cron Jobs tab that are not scheduled commands, so the OnCronJobsTab trait
// cannot describe them. Each records its runs in cron_job_status itself: the host maintenance
// timers through `artisan cron:record`, and deploy:check-lag for "Code Deployed".
// cron:publish-tab adds them to cron_job_registry alongside the scheduled commands.

$job = fn (string $command, string $name, string $description, string $schedule, int $interval, string $category) => [
    'command' => $command,
    'name' => $name,
    'description' => $description,
    'schedule' => $schedule,
    'interval_minutes' => $interval,
    'category' => $category,
];

return [
    'external' => [
        $job('deploy:green-master', 'Code Deployed', 'Overdue when a commit that passed CI on master has not been deployed within 7 days; deploy:check-lag works this out hourly from the production branch', 'Checked hourly', 10080, 'System'),

        // Systemd timers on the Docker host run scripts/maintenance/freegle-maint, which records
        // each run through `artisan cron:record`. A dry run is recorded too, with "Dry run:" first.
        $job('freegle-maint lb', 'OS Patching: Load Balancer', 'Patches and, when needed, reboots the load balancer (ha)', 'Weekly (Mon 4am UK time)', 10080, 'Host Maintenance'),
        $job('freegle-maint db', 'OS Patching: Data Nodes', 'Patches and reboots one Galera data node, db2 and db3 in alternate weeks, draining it first', 'Weekly (Tue 4:40am UTC)', 10080, 'Host Maintenance'),
        $job('freegle-maint mail', 'OS Patching: Mail Relay', 'Patches and, when needed, reboots the mail relay (bulk2)', 'Weekly (Wed 2:15am UTC)', 10080, 'Host Maintenance'),
        $job('freegle-maint docker', 'OS Patching: Docker Host', 'Patches and, when needed, reboots this Docker host; the run is recorded after the reboot', 'Weekly (Wed 11:35pm UTC)', 10080, 'Host Maintenance'),
        $job('freegle-maint arbitrator', 'OS Patching: Arbitrator', 'Patches and, when needed, reboots the Galera arbitrator (db1), stopping garbd first', 'Weekly (Fri 4:40am UTC)', 10080, 'Host Maintenance'),
        $job('freegle-maint reach', 'Road Map Refresh', "Carries the week's new road map into every routing server: builds the road network and regions, stages every post's notes, switches one server at a time", 'Weekly (Thu 1am UTC)', 10080, 'Host Maintenance'),
        $job('freegle-map-update', 'Map Data Update', "Brings the map's data up to date from OpenStreetMap. Red when an update fails or the data is more than three weeks old", 'Weekly (Mon 1:30am UTC)', 10080, 'Host Maintenance'),
        $job('freegle-map-file', 'Map File', 'Makes the file for the map that browsers draw for themselves, checks it and puts it in use. Red when a new one cannot be made, the one in use is more than three weeks old or the site cannot get it', 'Weekly (Mon 2:30am UTC)', 10080, 'Host Maintenance'),
        $job('freegle-maint rollout', 'OS Patching: Turn On Every Host', 'Which hosts are live and which still dry runs; overdue when no host has been made live for 14 days', 'When the live hosts change', 20160, 'Host Maintenance'),

        // Patch freshness: written by the batch host monitor (HostPatchTracker), not by freegle-maint,
        // so it covers every host whether its maintenance is live or a dry run. A failure means
        // something has been pending too long; overdue means the monitor has stopped probing the host.
        $job('host-patch db1', 'Patch Freshness: db1', 'How long security updates or a reboot have been pending on db1. Red when longer than its maintenance interval plus grace', 'Probed every 10 minutes', 60, 'Host Maintenance'),
        $job('host-patch db2', 'Patch Freshness: db2', 'How long security updates or a reboot have been pending on db2. Red when longer than its maintenance interval plus grace', 'Probed every 10 minutes', 60, 'Host Maintenance'),
        $job('host-patch db3', 'Patch Freshness: db3', 'How long security updates or a reboot have been pending on db3. Red when longer than its maintenance interval plus grace', 'Probed every 10 minutes', 60, 'Host Maintenance'),
        $job('host-patch bulk2', 'Patch Freshness: bulk2', 'How long security updates or a reboot have been pending on bulk2. Red when longer than its maintenance interval plus grace', 'Probed every 10 minutes', 60, 'Host Maintenance'),
        $job('host-patch ha', 'Patch Freshness: ha', 'How long security updates or a reboot have been pending on ha. Red when longer than its maintenance interval plus grace', 'Probed every 10 minutes', 60, 'Host Maintenance'),
        $job('host-patch docker', 'Patch Freshness: Docker Host', 'How long security updates or a reboot have been pending on the Docker host. Red when longer than its maintenance interval plus grace', 'Probed every 10 minutes', 60, 'Host Maintenance'),
    ],
];
