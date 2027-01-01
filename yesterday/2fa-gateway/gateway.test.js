// Runs the real gateway in front of stand-in backends. Start it with ./test.sh, which maps the
// backends' names to loopback addresses inside a throwaway container.
//
// WebSocket upgrades do not go through Express, so nothing Express does protects them.
const test = require('node:test');
const assert = require('node:assert/strict');
const http = require('http');
const vm = require('vm');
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
const servers = {};
// What the backup service says about a restore, for the pages that show it.
let restoreStatus = { inProgress: false };
let gateway;
let exited = false;
let log = '';
const KEY = 'test-admin-key';

function send(port, ip, { path = '/', upgrade = false, gatewayPort = 8084, adminKey, method = 'GET', from = {}, body } = {}) {
    return new Promise((resolve, reject) => {
        const headers = { host: `yesterday.example:${port}`, 'x-forwarded-port': String(port), ...from };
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
        const req = http.request({ host: '127.0.0.1', port: gatewayPort, method, path, headers, timeout: 4000 });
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
        req.end(body);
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
        servers[port] = server;
    }
    const backupService = http.createServer((req, res) => {
        hits.push(`yesterday-api ${req.method} ${req.url}`);
        res.setHeader('Content-Type', 'application/json');
        res.end(JSON.stringify(req.url === '/api/restore-status' ? restoreStatus : { ok: true }));
    });
    await new Promise((r) => backupService.listen(8082, 'yesterday-api', r));
    backupService.unref();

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

test('a WebSocket to a backend that does not take one does not stop the gateway', async () => {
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

// The gateway knows people by their IP address, so a request that another website makes their browser
// send looks like theirs.
const LOAD = '/api/backups/20261201/load';
const ELSEWHERE = {
    'the browser says it is from another site': { 'sec-fetch-site': 'cross-site', origin: 'https://other.example' },
    'the browser gives only an origin': { origin: 'https://other.example' },
    'the origin is hidden': { origin: 'null' },
    'another host under the same domain': { 'sec-fetch-site': 'same-site', origin: 'https://pages.example' },
    'the browser says same-site but gives no origin': { 'sec-fetch-site': 'same-site' }
};
for (const [how, from] of Object.entries(ELSEWHERE)) {
    test(`a change sent from another website is refused: ${how}`, async () => {
        for (const [port, path] of [[8444, LOAD], [8447, '/index.php?route=/sql'], [8448, '/api/v1/messages']]) {
            hits.length = 0;
            assert.equal((await send(port, ADMIN, { method: 'POST', path, from })).status, 403, String(port));
            assert.deepEqual(hits, []);
        }
    });
}

test('a change sent from our own pages goes through', async () => {
    for (const from of [
        { 'sec-fetch-site': 'same-origin', origin: 'https://yesterday.example:8444' },
        { 'sec-fetch-site': 'same-site', origin: 'https://yesterday.example:8446' },
        { origin: 'https://yesterday.example:8444' },
        {}
    ]) {
        hits.length = 0;
        assert.equal((await send(8444, ADMIN, { method: 'POST', path: LOAD, from })).status, 200, JSON.stringify(from));
        assert.deepEqual(hits, [`yesterday-api POST ${LOAD}`]);
    }
});

test('following a link from another website works, and so does the API, which asks for its own login', async () => {
    const from = ELSEWHERE['the browser says it is from another site'];
    assert.match((await send(8447, ADMIN, { from })).body, /page from freegle-phpmyadmin/);
    assert.match((await send(8193, SUPPORT, { method: 'POST', path: '/apiv2/session', from })).body, /page from freegle-apiv2/);
});

const MARKUP = '<img src=x onerror=alert(1)>';

test('the login page shows what the backup service says as text', async () => {
    const page = (await send(8444, STRANGER)).body;
    const script = page.match(/<script>([\s\S]*?)<\/script>/g).find((s) => s.includes('/api/restore-status'));
    const el = { style: {}, text: '', append: (...n) => (el.text += n.map((x) => (x.br ? '\n' : x)).join('')) };
    Object.defineProperty(el, 'textContent', { set: (v) => (el.text = v), get: () => el.text });
    Object.defineProperty(el, 'innerHTML', { set: () => assert.fail('the message was put into the page as HTML') });
    const answer = { inProgress: true, message: MARKUP, status: 'preparing', eta: { estimatedMinutesRemaining: 5 } };
    vm.runInNewContext(script.replace(/<\/?script>/g, ''), {
        document: { getElementById: () => el, createElement: () => ({ br: true }) },
        fetch: async () => ({ json: async () => answer }),
        console
    });
    await new Promise((r) => setTimeout(r, 50));
    assert.equal(el.text, `⏳ Restore in progress: ${MARKUP}\nETA: ~5 minutes`);
});

test('the page shown during a restore treats everything it is told as text', async () => {
    servers[8448].close();
    servers[8448].closeAllConnections();
    restoreStatus = { inProgress: true, status: MARKUP, message: MARKUP, filesRemaining: MARKUP, eta: { currentPhase: MARKUP, phaseIndex: MARKUP, totalPhases: MARKUP, estimatedMinutesRemaining: MARKUP } };
    const got = await send(8448, ADMIN);
    assert.equal(got.status, 503);
    assert.match(got.body, /Yesterday is restoring/);
    assert.equal(got.body.includes('<img src=x'), false);
    assert.match(got.body, /&lt;img src=x/);

    restoreStatus = { inProgress: true, status: 'preparing', filesRemaining: 12, eta: { currentPhase: 'preparing', phaseIndex: 5, totalPhases: 9, estimatedMinutesRemaining: 7 } };
    const usual = (await send(8448, ADMIN)).body;
    assert.match(usual, /Preparing database/);
    assert.match(usual, /ETA: ~7 minutes/);
    assert.match(usual, /Step 5 of 9/);
    assert.match(usual, /12 files remaining/);
});

function login(ip, fields, json = false) {
    const body = json ? JSON.stringify(fields) : new URLSearchParams(fields).toString();
    const type = json ? 'application/json' : 'application/x-www-form-urlencoded';
    return send(8444, ip, { method: 'POST', path: '/auth/login', body, from: { 'content-type': type } });
}

test('a login with a name that is not a user gets the login page, and the gateway keeps running', async () => {
    for (const username of ['constructor', '__proto__', 'toString', 'hasOwnProperty']) {
        const got = await login('198.51.100.1', { username, password: 'pw', token: '123456' });
        assert.equal(got.status, 200, username);
        assert.match(got.body, /Invalid credentials/, username);
    }
    const got = await login('198.51.100.1', { username: 'constructor', password: ['a', 'b'], token: '123456' }, true);
    assert.equal(got.status, 200);
    assert.match(got.body, /required|Invalid credentials/);
    await new Promise((r) => setTimeout(r, 200));
    assert.equal(exited, false, 'the gateway must keep running');
    assert.equal((await send(8444, null, { path: '/health' })).status, 200);
});

test('the login limit counts each address on its own', async () => {
    let last;
    for (let i = 0; i < 21; i++) last = await login('198.51.100.2', { username: 'nobody', password: 'pw', token: '1' });
    assert.equal(last.status, 429);
    const other = await login('198.51.100.3', { username: 'nobody', password: 'pw', token: '1' });
    assert.equal(other.status, 200);
});

test('the login limit counts by the address the proxy added, whatever comes before it', async () => {
    let last;
    for (let i = 0; i < 21; i++) {
        last = await login(`192.0.2.${i + 1}, 198.51.100.4`, { username: 'nobody', password: 'pw', token: '1' });
    }
    assert.equal(last.status, 429);
});

test('a Docker address put in front of the real one does not let anyone in', async () => {
    hits.length = 0;
    const got = await send(8447, '172.17.0.5, ' + STRANGER);
    assert.doesNotMatch(got.body, /page from/);
    assert.deepEqual(hits, []);
});
