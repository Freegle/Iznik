// Runs the real backup service. Start it with ./test.sh, which gives it a throwaway /data.
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const { spawn } = require('child_process');

const TRIGGER = '/data/restore-trigger';
let service;

test.before(async () => {
    service = spawn('node', ['server.js'], { env: { ...process.env, PORT: '8082' }, stdio: 'ignore' });
    for (let i = 0; i < 50; i++) {
        const up = await fetch('http://127.0.0.1:8082/health').then((r) => r.ok, () => false);
        if (up) return;
        await new Promise((r) => setTimeout(r, 100));
    }
});
test.after(() => service.kill());

test('a backup is loaded only by its eight-digit date', async () => {
    for (const date of ['2026-12-01', '202612010', '2026120', 'latest', '20261201%0A', '20261201"%2C"status"%3A"preparing', '%3Cb%3E', '20261201%2Fx']) {
        const got = await fetch(`http://127.0.0.1:8082/api/backups/${date}/load`, { method: 'POST' });
        assert.equal(got.status, 400, date);
        assert.equal(fs.existsSync(TRIGGER), false, date);
        assert.equal((await fetch(`http://127.0.0.1:8082/api/backups/${date}/progress`)).status, 400, date);
    }

    assert.equal((await fetch('http://127.0.0.1:8082/api/backups/20261201/load', { method: 'POST' })).status, 200);
    assert.equal(fs.readFileSync(TRIGGER, 'utf8'), '20261201');
    assert.equal((await fetch('http://127.0.0.1:8082/api/backups/20261201/progress')).status, 200);
});
