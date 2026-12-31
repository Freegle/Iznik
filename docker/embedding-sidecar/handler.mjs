// The HTTP handler for the embedding service, kept apart from the model so it
// can be tested without loading it.

export const EMBEDDING_DIM = 256;

// The whole body, in characters.
export const MAX_BODY = 100_000;

// The batch sends at most 256 texts at once (ItemClusterService).
export const MAX_TEXTS = 256;

// Longer than this and the text is past what the model reads anyway (8,192
// tokens), so the rest is cut off rather than costing time.
export const MAX_TEXT_LENGTH = 32_768;

function log(fields) {
  console.log(JSON.stringify(fields));
}

function send(res, status, body) {
  // A reply that has already started cannot be replaced, and a client that has
  // gone needs no answer.
  if (res.headersSent || res.destroyed) {
    return;
  }
  res.writeHead(status, { 'Content-Type': 'application/json' });
  res.end(JSON.stringify(body));
}

// Returns an error message, or null when the texts can be embedded.
export function checkTexts(texts) {
  if (!Array.isArray(texts) || texts.length === 0) {
    return 'texts must be a non-empty array';
  }
  if (texts.length > MAX_TEXTS) {
    return `at most ${MAX_TEXTS} texts at once`;
  }
  if (!texts.every((t) => typeof t === 'string')) {
    return 'every text must be a string';
  }
  return null;
}

// embed(prefixedTexts) returns the model output: { dims, data }.
export function makeHandler(embed) {
  async function handle(req, res) {
    if (req.method === 'GET' && req.url === '/health') {
      send(res, 200, { status: 'ok' });
      return;
    }

    if (req.method !== 'POST' || req.url !== '/embed') {
      res.writeHead(404);
      res.end('Not found');
      return;
    }

    let body = '';
    for await (const chunk of req) {
      body += chunk;
      if (body.length > MAX_BODY) {
        send(res, 413, { error: 'Request too large' });
        return;
      }
    }

    let texts;
    try {
      texts = JSON.parse(body).texts;
    } catch (e) {
      send(res, 400, { error: 'body must be JSON' });
      return;
    }
    const problem = checkTexts(texts);
    if (problem) {
      send(res, 400, { error: problem });
      return;
    }
    texts = texts.map((t) => t.slice(0, MAX_TEXT_LENGTH));

    const t0 = process.hrtime.bigint();
    // Prefix for query embedding (vs "search_document:" for documents)
    const output = await embed(texts.map((t) => `search_query: ${t}`));
    const dim = output.dims[1];

    const embeddings = [];
    for (let i = 0; i < texts.length; i++) {
      const vec = [];
      for (let j = 0; j < EMBEDDING_DIM; j++) {
        vec.push(output.data[i * dim + j]);
      }
      // Re-normalize after Matryoshka truncation from 768 → 256 dims.
      let norm = 0;
      for (let j = 0; j < EMBEDDING_DIM; j++) norm += vec[j] * vec[j];
      norm = Math.sqrt(norm);
      embeddings.push(vec.map((v) => v / norm));
    }

    send(res, 200, { embeddings });

    const elapsedMs = Number(process.hrtime.bigint() - t0) / 1e6;
    const fp = embeddings[0]
      .slice(0, 4)
      .map((v) => v.toFixed(4))
      .join(',');
    const sample =
      texts[0].length > 40 ? texts[0].slice(0, 40) + '...' : texts[0];
    log({
      level: 'info',
      event: 'embed',
      count: texts.length,
      elapsed_ms: Number(elapsedMs.toFixed(2)),
      first_text_len: texts[0].length,
      first_text: sample,
      fp,
    });
  }

  // Everything, the body read included, is inside one catch: an error here
  // must answer 500 (or nothing, if the client has gone), never end the process.
  return async (req, res) => {
    const t0 = process.hrtime.bigint();
    try {
      await handle(req, res);
    } catch (e) {
      const elapsedMs = Number(process.hrtime.bigint() - t0) / 1e6;
      send(res, 500, { error: e.message });
      log({
        level: 'error',
        event: 'embed',
        elapsed_ms: Number(elapsedMs.toFixed(2)),
        error: e.message,
      });
    }
  };
}
