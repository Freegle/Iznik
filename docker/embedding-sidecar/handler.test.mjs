// node --test docker/embedding-sidecar/handler.test.mjs
import { test, before, after } from 'node:test';
import assert from 'node:assert/strict';
import { createServer, request } from 'node:http';
import { connect } from 'node:net';

const { makeHandler, MAX_TEXTS, MAX_TEXT_LENGTH } = await import(
  process.env.EMBED_HANDLER || './handler.mjs'
);

// A stand-in for the model: 768 dimensions per text, all ones.
const seen = [];
async function fakeEmbed(texts) {
  seen.push(texts);
  return { dims: [texts.length, 768], data: new Float32Array(texts.length * 768).fill(1) };
}

let server;
let port;
const crashes = [];
const onCrash = (e) => crashes.push(e);

before(async () => {
  process.on('unhandledRejection', onCrash);
  process.on('uncaughtException', onCrash);
  server = createServer(makeHandler(fakeEmbed));
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  port = server.address().port;
});

after(() => {
  server.close();
  process.off('unhandledRejection', onCrash);
  process.off('uncaughtException', onCrash);
});

function post(body) {
  return new Promise((resolve, reject) => {
    const req = request(
      { host: '127.0.0.1', port, method: 'POST', path: '/embed', headers: { 'Content-Type': 'application/json' } },
      (res) => {
        let data = '';
        res.on('data', (c) => (data += c));
        res.on('end', () => resolve({ status: res.statusCode, body: data }));
      }
    );
    req.on('error', reject);
    req.end(typeof body === 'string' ? body : JSON.stringify(body));
  });
}

const tick = () => new Promise((r) => setTimeout(r, 50));

test('embeds a list of strings', async () => {
  const r = await post({ texts: ['sofa', 'table'] });
  assert.equal(r.status, 200);
  const { embeddings } = JSON.parse(r.body);
  assert.equal(embeddings.length, 2);
  assert.equal(embeddings[0].length, 256);
});

test('a text that is not a string is refused and nothing fails', async () => {
  for (const texts of [[null], [1], [{}], ['sofa', null]]) {
    const r = await post({ texts });
    assert.equal(r.status, 400, JSON.stringify(texts));
  }
  await tick();
  assert.deepEqual(crashes, []);
});

test('too many texts are refused', async () => {
  const r = await post({ texts: new Array(MAX_TEXTS + 1).fill('a') });
  assert.equal(r.status, 400);
  const ok = await post({ texts: new Array(MAX_TEXTS).fill('a') });
  assert.equal(ok.status, 200);
});

test('a very long text is cut to what the model reads', async () => {
  seen.length = 0;
  const r = await post({ texts: ['x'.repeat(MAX_TEXT_LENGTH + 5000)] });
  assert.equal(r.status, 200);
  assert.equal(seen[0][0].length, 'search_query: '.length + MAX_TEXT_LENGTH);
});

test('a client that goes away halfway through the body does not end the process', async () => {
  await new Promise((resolve) => {
    const s = connect(port, '127.0.0.1', () => {
      s.write(
        'POST /embed HTTP/1.1\r\nHost: x\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{"texts":["so'
      );
      setTimeout(() => {
        s.destroy();
        resolve();
      }, 50);
    });
  });
  await tick();
  assert.deepEqual(crashes, []);
  const r = await post({ texts: ['still here'] });
  assert.equal(r.status, 200);
});
