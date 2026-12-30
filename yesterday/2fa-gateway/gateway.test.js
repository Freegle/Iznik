// Runs the real gateway in front of stand-in backends. Start it with ./test.sh, which maps the
// backends' names to loopback addresses inside a throwaway container.
//
// WebSocket upgrades do not go through Express, so nothing Express does protects them.
const test = require('node:test');
const assert = require('node:assert/strict');
const http = require('http');
const fs = require('fs');
const { spawn } = require('child_process');

const BACKENDS = {
    8444: ['yesterday-index', 80],
    8445: ['freegle-freegle-dev', 3002],
    8446: ['freegle-modtools-dev', 3000],
    8447: ['freegle-phpmyadmin', 80],
    8448: ['freegle-mailhog', 8025],
    8193: ['freegle-apiv2', 8192]
};
const STRANGER = '203.0.113.5';
const SUPPORT = '203.0.113.6';
const ADMIN = '203.0.113.7';

const hits = [];
let gateway;
let exited = false;
let log = '';
const KEY = 'test-admin-key';

function send(port, ip, { path = '/', upgrade = false, gatewayPort = 8084, adminKey } = {}) {
    return new Promise((resolve, reject) => {
        const headers = { 'x-forwarded-port': String(port) };
        if (ip) headers['x-forwarded-for'] = ip;
        if (adminKey !== undefined) headers['x-admin-key'] = adminKey;
        if (upgrade) {
            Object.assign(headers, {
                connection: 'Upgrade',
                upgrade: 'websocket',
                'sec-websocket-version': '13',
                'sec-websocket-key': 'dGhlIHNhbXBsZSBub25jZQ=='
            });
        }
        const req = http.request({ host: '127.0.0.1', port: gatewayPort, path, headers, timeout: 4000 });
        req.on('response', (res) => {
            let body = '';
            res.on('data', (d) => (body += d));
            res.on('end', () => resolve({ status: res.statusCode, body }));
            res.on('error', () => resolve({ status: res.statusCode, body }));
        });
        req.on('upgrade', (res, socket) => {
            socket.once('data', (d) => {
                resolve({ status: 101, body: String(d) });
                socket.destroy();
            });
            socket.write('ping');
        });
        req.on('timeout', () => req.destroy(new Error('timeout')));
        req.on('error', (e) => resolve({ status: 0, body: e.message }));
        req.end();
    });
}

function start(port, env) {
    const child = spawn('node', ['server.js'], {
        env: { PATH: process.env.PATH, PORT: String(port), USERS_FILE: '/tmp/gw/users.json', WHITELIST_FILE: '/tmp/gw/ips.json', ...env },
        stdio: ['ignore', 'pipe', 'pipe']
    });
    child.stdout.on('data', (d) => (log += d));
    child.stderr.on('data', (d) => (log += d));
    return child;
}

async function ready(gatewayPort) {
    for (let i = 0; i < 50 && (await send(8444, null, { path: '/health', gatewayPort })).status !== 200; i++) {
        await new Promise((r) => setTimeout(r, 100));
    }
}

test.before(async () => {
    for (const [port, [host, listen]] of Object.entries(BACKENDS)) {
        const server = http.createServer((req, res) => {
            hits.push(`${host} ${req.url}`);
            res.end(`page from ${host}`);
        });
        // phpMyAdmin and the API answer an upgrade request with an ordinary page.
        if (!['8447', '8193'].includes(port)) {
            server.on('upgrade', (req, socket) => {
                hits.push(`${host} ${req.url}`);
                socket.write('HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n');
                socket.on('data', (d) => socket.write(`${host} echoes ${d}`));
                socket.on('error', () => {});
            });
        }
        await new Promise((r) => server.listen(listen, host, r));
        server.unref();
    }

    const expires = Date.now() + 3600000;
    fs.mkdirSync('/tmp/gw', { recursive: true });
    fs.writeFileSync('/tmp/gw/users.json', '{}');
    fs.writeFileSync('/tmp/gw/ips.json', JSON.stringify({
        [SUPPORT]: { username: 'sam', permission: 'Support', expires },
        [ADMIN]: { username: 'alex', permission: 'Admin', expires }
    }));
    gateway = start(8084, { YESTERDAY_ADMIN_KEY: KEY, PERMANENT_WHITELIST_IPS: '203.0.113.99' });
    gateway.on('exit', () => (exited = true));
    await ready(8084);

    // The proxy only starts listening for upgrades once it has proxied an ordinary request.
    assert.match((await send(8444, ADMIN)).body, /page from yesterday-index/);
});

test.after(() => gateway.kill());

for (const port of Object.keys(BACKENDS)) {
    test(`port ${port}: a stranger gets the login page`, async () => {
        hits.length = 0;
        assert.match((await send(port, STRANGER)).body, /password/i);
        assert.deepEqual(hits, []);
    });

    test(`port ${port}: a stranger's upgrade request is refused before any backend sees it`, async () => {
        hits.length = 0;
        const got = await send(port, STRANGER, { upgrade: true, path: '/secret' });
        assert.deepEqual(hits, []);
        assert.equal(got.status, 401);
        assert.doesNotMatch(got.body, /page from|echoes/);
        assert.equal(exited, false, 'the gateway must keep running');
    });
}

test('a Support login may open a WebSocket to the dev sites, not to the admin tools', async () => {
    assert.match((await send(8445, SUPPORT, { upgrade: true })).body, /freegle-freegle-dev echoes ping/);
    assert.match((await send(8446, SUPPORT, { upgrade: true })).body, /freegle-modtools-dev echoes ping/);
    hits.length = 0;
    assert.equal((await send(8447, SUPPORT, { upgrade: true })).status, 403);
    assert.equal((await send(8448, SUPPORT, { upgrade: true })).status, 403);
    assert.deepEqual(hits, []);
});

test('an Admin login may open one to the admin tools and the front page', async () => {
    assert.match((await send(8448, ADMIN, { upgrade: true })).body, /freegle-mailhog echoes ping/);
    assert.match((await send(8444, ADMIN, { upgrade: true })).body, /yesterday-index echoes ping/);
    assert.equal(exited, false);
});

test('a WebSocket to a backend that is down does not stop the gateway', async () => {
    assert.notEqual((await send(8444, ADMIN, { upgrade: true, path: '/api/x' })).status, 101);
    await new Promise((r) => setTimeout(r, 300));
    assert.equal(exited, false);
});

test('ordinary requests still follow the same rules', async () => {
    assert.match((await send(8447, ADMIN)).body, /page from freegle-phpmyadmin/);
    assert.equal((await send(8447, SUPPORT)).status, 403);
    assert.match((await send(8193, SUPPORT)).body, /page from freegle-apiv2/);
});

test('the health page says only that the gateway is up', async () => {
    const got = await send(8444, STRANGER, { path: '/health' });
    assert.equal(got.status, 200);
    assert.deepEqual(JSON.parse(got.body), { status: 'ok' });
});

test('the admin key works, and is not written to the log', async () => {
    assert.equal((await send(8444, STRANGER, { path: '/admin/users', adminKey: KEY })).status, 200);
    assert.equal((await send(8444, STRANGER, { path: '/admin/users', adminKey: 'wrong' })).status, 403);
    assert.match(log, /listening on port 8084/);
    assert.equal(log.includes(KEY), false);
});

test('with no admin key set, no key is accepted', async () => {
    for (const env of [{}, { YESTERDAY_ADMIN_KEY: '' }]) {
        const other = start(8094, env);
        try {
            await ready(8094);
            for (const adminKey of [undefined, '', 'changeme', 'undefined']) {
                const got = await send(8444, STRANGER, { path: '/admin/users', adminKey, gatewayPort: 8094 });
                assert.equal(got.status, 403, String(adminKey));
            }
        } finally {
            other.kill();
            await new Promise((r) => other.on('exit', r));
        }
    }
});
