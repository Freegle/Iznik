import { pipeline, env } from '@huggingface/transformers';
import { createServer } from 'http';
import { cpus } from 'os';
import { makeHandler } from './handler.mjs';

const PORT = process.env.PORT || 3200;

// How many threads the ONNX C runtime uses for a single inference.
//   intraOpNumThreads — tiles each GEMM matmul across N threads, reducing
//     per-inference latency proportional to core count (the parallel algorithm).
//   interOpNumThreads — runs independent graph nodes concurrently; the Q, K, V
//     projection matmuls in each transformer layer fire simultaneously.
// Without onnxruntime-node installed @huggingface/transformers falls back to
// WASM which ignores these options. With it, the native C++ runtime uses them.
const NUM_THREADS = parseInt(process.env.ONNX_NUM_THREADS || String(cpus().length), 10);

env.cacheDir = process.env.HF_CACHE_DIR || '/app/model-cache';

console.log(JSON.stringify({ level: 'info', event: 'startup', num_threads: NUM_THREADS }));

// NOTE: `quantized` is a transformers.js **v2** option and is ignored by the v3
// runtime we are on: this loads the fp32 model.onnx (~547MB), not an int8 one.
// Leave it that way. The 194k embeddings in messages_embeddings were all
// generated fp32, and switching this process to `dtype: 'q8'` would quantize
// query vectors only, putting them in a different space from every stored
// document vector. Changing it means re-embedding the whole corpus first.
const extractor = await pipeline(
  'feature-extraction',
  'nomic-ai/nomic-embed-text-v1.5',
  {
    quantized: true,
    session_options: {
      intraOpNumThreads: NUM_THREADS,
      interOpNumThreads: NUM_THREADS,
    },
  }
);

console.log(JSON.stringify({ level: 'info', event: 'model_loaded', num_threads: NUM_THREADS }));

// Warm up the ONNX session before we start accepting requests. Loading the model
// weights (above) is not enough: the first actual inference pays a large one-time
// cost (session graph optimisation + memory-arena allocation) — measured at ~20s.
// Without this, the first real user search after every deploy/restart eats that
// latency. Now that vector search is every caller's default, run one throwaway
// inference here so that cost lands at startup instead of on a user.
{
  const t0 = process.hrtime.bigint();
  try {
    await extractor(['search_query: warmup'], { pooling: 'mean', normalize: true });
    const warmMs = Number(process.hrtime.bigint() - t0) / 1e6;
    console.log(JSON.stringify({ level: 'info', event: 'warmup', elapsed_ms: Number(warmMs.toFixed(2)) }));
  } catch (e) {
    console.log(JSON.stringify({ level: 'error', event: 'warmup', error: e.message }));
  }
}

const server = createServer(
  makeHandler((texts) => extractor(texts, { pooling: 'mean', normalize: true }))
);

server.listen(PORT, () => {
  console.log(JSON.stringify({ level: 'info', event: 'listening', port: PORT }));
});
