// catalog-node is the Node calibration port of the Go `catalog` domain
// service (Story 6, spec-autoscaler-readiness, CAP-8). It is NOT part of
// the shipped benchmark: it exists so Story 8.7 can measure a real
// runtime's own startup behaviour, and so the G3 recorder's "works
// against a single pod of any runtime" promise is proven rather than
// assumed.
//
// Everything observable here is a deliberate copy of cmd/catalog +
// internal/domain/catalog + internal/metricsmw: same flags, same routes,
// same JSON bodies, same X-Cache semantics, same three AD-4 metric
// families with the same names, labels, types and histogram buckets. See
// ../README.md for the contract and for what must never drift.
//
// There is deliberately no warm-up dial: the flag that configures one is
// rejected at startup (parseArgs), because a silently ignored dial config
// would make 8.7 measure a curve that was never applied.
'use strict';

const http = require('node:http');
const { Pool } = require('pg');
const { createClient } = require('redis');
const prom = require('prom-client');

// --- the shared contract (README.md "Observable surface") -------------

const SERVICE = 'catalog';
const RUNTIME = 'node';
const PROG = 'catalog-node';
// The AD-4 `route` label value for the one domain route. It is the Go
// ServeMux pattern string verbatim, because metricsmw resolves the label
// from that pattern and Prometheus/the recorder select on the value.
const DOMAIN_ROUTE = 'GET /catalog/{id}';
const DEFAULT_PRODUCT_ID = 'widget-1';
const SEED_PRODUCT_NAME = 'Widget';
const SEED_PRODUCT_PRICE_CENTS = 1999;
// internal/startup: one independent 30s budget per startup step, 1s
// between attempts.
const STEP_TIMEOUT_MS = 30_000;
const RETRY_INTERVAL_MS = 1_000;
// cmd/catalog's readinessCheckTimeout.
const READINESS_TIMEOUT_MS = 2_000;
const SHUTDOWN_TIMEOUT_MS = 10_000;
// internal/metricsmw's bucket boundaries, pinned so quantiles are
// comparable across the four runtimes. The sub-millisecond half was
// added by Story 10.1 (spec-calibration-records, 2026-12-22): the
// previous eleven were client_golang's defaults, whose 5ms floor sat
// ABOVE this service's whole latency distribution, so every runtime's
// p95 interpolated to ~4.75ms whatever it did. Measured at the ratified
// 200 req/s, catalog's mean is 0.1294ms. CHANGE ALL FOUR RUNTIMES AND
// conformance.sh's EXPECTED_BUCKETS TOGETHER -- test_calibration.py's
// HistogramBucketsAgreeAcrossEveryRuntime fails otherwise, which is how
// the drift this comment used to permit was found.
const BUCKETS = [
  0.00005, 0.0001, 0.00025, 0.0005, 0.001, 0.0025,
  0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10,
];

const cacheKey = (id) => `catalog:product:${id}`;

// --- flags ------------------------------------------------------------

// The chart renders every flag in the space-separated `--flag value`
// form, so that is the only form parsed here.
const FLAG_DEFAULTS = Object.freeze({
  '--addr': ':8080',
  '--redis-addr': 'redis:6379',
  '--postgres-host': 'postgres-catalog',
  '--postgres-port': '5432',
  '--postgres-user': 'cloudbench',
  '--postgres-db': 'catalog',
});

function parseArgs(argv) {
  const flags = { ...FLAG_DEFAULTS };
  for (let i = 0; i < argv.length; i++) {
    const arg = argv[i];
    // Matches `--warmup-config value` and `--warmup-config=value` alike:
    // the whole point is that no spelling of it can be ignored.
    if (arg === '--warmup-config' || arg.startsWith('--warmup-config=')) {
      throw new Error(
        `--warmup-config is not supported by the ${RUNTIME} calibration port of catalog: ` +
          'the warm-up dial exists only in the Go cmd/catalog, and these ports are ' +
          'measured on their own real startup behaviour (spec-autoscaler-readiness ' +
          'Story 6 / sprint 8.6). Deploy this image ' +
          'with catalog.warmup.enabled=false.'
      );
    }
    if (!(arg in flags)) {
      throw new Error(`unknown argument ${JSON.stringify(arg)} (flags take the form "--flag value")`);
    }
    if (i + 1 >= argv.length) {
      throw new Error(`flag ${arg} needs a value`);
    }
    flags[arg] = argv[++i];
  }
  return flags;
}

// splitAddr splits Go's `host:port` / `:port` listen address.
function splitAddr(addr) {
  const idx = addr.lastIndexOf(':');
  if (idx < 0) {
    throw new Error(`--addr ${JSON.stringify(addr)} must be in host:port form`);
  }
  const port = Number(addr.slice(idx + 1));
  if (!Number.isInteger(port) || port <= 0) {
    throw new Error(`--addr ${JSON.stringify(addr)} has no valid port`);
  }
  return { host: addr.slice(0, idx), port };
}

// --- metrics (AD-4) ---------------------------------------------------

// Default metrics are what supplies process_cpu_seconds_total, which the
// G3 recorder requires and refuses to run without.
prom.collectDefaultMetrics();

// prom-client sources process_cpu_seconds_total from /proc, so it is
// absent on a non-Linux build. The G3 recorder
// (internal/scaleout.parseScrape) rejects a scrape without it, and a pod
// missing it sits in ready-warming forever with no stated cause, so its
// absence is a startup failure here rather than a silent one later -- the
// same check the Java and Python ports make.
const PROCESS_CPU_METRIC = 'process_cpu_seconds_total';

async function assertProcessCpuExported() {
  const exposition = await prom.register.metrics();
  if (!exposition.includes(`\n${PROCESS_CPU_METRIC} `)) {
    throw new Error(
      `${PROCESS_CPU_METRIC} is not exported by prom-client's default metrics on this ` +
        'platform; the scale-out delay recorder cannot judge this pod without it'
    );
  }
}

const requestsOffered = new prom.Counter({
  name: 'cloudbench_requests_offered_total',
  help: 'Total number of requests offered to a domain service, labeled by service and route.',
  labelNames: ['service', 'route'],
});
const requestsServed = new prom.Counter({
  name: 'cloudbench_requests_served_total',
  help: 'Total number of requests a domain service served successfully (2xx/3xx only), labeled by service and route.',
  labelNames: ['service', 'route'],
});
const requestDuration = new prom.Histogram({
  name: 'cloudbench_request_duration_seconds',
  help: 'Observed request duration in seconds for a domain service, labeled by service and route.',
  labelNames: ['service', 'route'],
  buckets: BUCKETS,
});

// --- helpers ----------------------------------------------------------

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function errText(err) {
  if (!err) return 'unknown error';
  return err.message || String(err);
}

// retry mirrors internal/startup.Retry: a fresh 30s budget per step, a
// 1s pause between attempts, and an error naming the step.
async function retry(what, attempt) {
  const deadline = Date.now() + STEP_TIMEOUT_MS;
  let lastErr;
  for (;;) {
    try {
      await attempt();
      return;
    } catch (err) {
      lastErr = err;
    }
    if (Date.now() >= deadline) {
      throw new Error(`${what}: not ready within ${STEP_TIMEOUT_MS / 1000}s: ${errText(lastErr)}`);
    }
    await sleep(RETRY_INTERVAL_MS);
  }
}

async function withTimeout(promise, ms, what) {
  let timer;
  try {
    return await Promise.race([
      promise,
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error(`${what} timed out after ${ms}ms`)), ms);
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

// Postgres' duplicate_table/unique_violation are tolerated as a no-op,
// exactly as cmd/catalog's ignoreAlreadyExists does, so two replicas
// racing the same startup SQL both succeed.
const ALREADY_EXISTS = new Set(['42P07', '23505']);
function ignoreAlreadyExists(err) {
  if (err && ALREADY_EXISTS.has(err.code)) return;
  throw err;
}

// --- responses --------------------------------------------------------

function writeJSON(res, status, body, extraHeaders = {}) {
  res.writeHead(status, { 'Content-Type': 'application/json', ...extraHeaders });
  res.end(body);
  return status;
}

function writeError(res, status, message) {
  // json.NewEncoder writes a trailing newline; the Go service's error
  // bodies carry one, so these do too.
  return writeJSON(res, status, JSON.stringify({ error: message }) + '\n');
}

function writeText(res, status, body) {
  res.writeHead(status, { 'Content-Type': 'text/plain; charset=utf-8' });
  res.end(body);
  return status;
}

// --- main -------------------------------------------------------------

async function main() {
  const flags = parseArgs(process.argv.slice(2));
  const { host, port } = splitAddr(flags['--addr']);
  await assertProcessCpuExported();

  // The password comes from the environment only (a Kubernetes Secret),
  // never a flag, so it never appears in this process's argv.
  const password = process.env.POSTGRES_PASSWORD;
  if (!password) {
    throw new Error('POSTGRES_PASSWORD environment variable is required');
  }

  const pool = new Pool({
    host: flags['--postgres-host'],
    port: Number(flags['--postgres-port']),
    user: flags['--postgres-user'],
    database: flags['--postgres-db'],
    password,
    // Bounded like the Java port's Hikari connectionTimeout: without it a
    // connected-but-stalled Postgres holds a request open indefinitely,
    // where the Go original fails it.
    connectionTimeoutMillis: READINESS_TIMEOUT_MS,
  });
  // An idle client erroring out must not take the process down; the next
  // request surfaces it as a 500 instead.
  pool.on('error', (err) => console.error(`${PROG}: postgres pool error: ${errText(err)}`));

  await retry(`${SERVICE}: prepare postgres schema`, async () => {
    try {
      await pool.query(
        `CREATE TABLE IF NOT EXISTS products (
                id TEXT PRIMARY KEY,
                name TEXT NOT NULL,
                price_cents BIGINT NOT NULL
        )`
      );
    } catch (err) {
      ignoreAlreadyExists(err);
    }
  });
  await retry(`${SERVICE}: seed product`, async () => {
    try {
      await pool.query(
        'INSERT INTO products (id, name, price_cents) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING',
        [DEFAULT_PRODUCT_ID, SEED_PRODUCT_NAME, SEED_PRODUCT_PRICE_CENTS]
      );
    } catch (err) {
      ignoreAlreadyExists(err);
    }
  });

  // disableOfflineQueue makes a command fail immediately while the
  // connection is down instead of queueing it: the Go client's Redis
  // failure is a fast error the handler turns into a 500, and a queued
  // command would turn the same outage into a hanging request.
  const redis = createClient({
    url: `redis://${flags['--redis-addr']}`,
    disableOfflineQueue: true,
    socket: { reconnectStrategy: (attempt) => Math.min(100 * 2 ** attempt, 2_000) },
  });
  redis.on('error', (err) => console.error(`${PROG}: redis error: ${errText(err)}`));
  // go-redis connects lazily, so an unreachable Redis fails /readyz
  // rather than startup. Connecting in the background keeps that
  // behaviour here: the process serves (and fails readiness) while the
  // connection is still being established.
  connectRedisForever(redis);

  const server = http.createServer((req, res) => {
    handle(req, res, pool, redis).catch((err) => {
      console.error(`${PROG}: unhandled request error: ${errText(err)}`);
      if (!res.headersSent) res.writeHead(500);
      res.end();
    });
  });

  await new Promise((resolve, reject) => {
    server.once('error', reject);
    // An empty host means "every interface", matching Go's ":8080".
    if (host === '') server.listen(port, resolve);
    else server.listen(port, host, resolve);
  });
  console.log(`${PROG}: listening on ${host}:${port}`);

  await shutdownOnSignal(server, pool, redis);
}

async function connectRedisForever(redis) {
  for (;;) {
    try {
      await redis.connect();
      console.log(`${PROG}: connected to redis`);
      return;
    } catch (err) {
      console.error(`${PROG}: connect to redis: ${errText(err)}`);
      await sleep(RETRY_INTERVAL_MS);
    }
  }
}

function shutdownOnSignal(server, pool, redis) {
  return new Promise((resolve) => {
    const stop = (signal) => {
      console.log(`${PROG}: ${signal} received, shutting down`);
      const forced = setTimeout(() => {
        console.error(`${PROG}: shutdown timed out after ${SHUTDOWN_TIMEOUT_MS}ms`);
        resolve();
      }, SHUTDOWN_TIMEOUT_MS);
      server.close(async () => {
        clearTimeout(forced);
        await pool.end().catch(() => {});
        await redis.quit().catch(() => {});
        resolve();
      });
      // Idle keep-alive sockets would otherwise hold close() open for
      // their whole timeout.
      server.closeIdleConnections();
    };
    process.once('SIGTERM', () => stop('SIGTERM'));
    process.once('SIGINT', () => stop('SIGINT'));
  });
}

// --- request handling -------------------------------------------------

// The probe/scrape surface is a sibling of the domain route and is never
// instrumented (metricsmw's excludedRoutes): counting it would make
// /metrics measure its own scrapes, and would put probe traffic in the
// served/offered rates the benchmark scores.
const PROBE_PATHS = new Set(['/healthz', '/readyz', '/metrics']);
const DOMAIN_PATH = /^\/catalog\/([^/]+)$/;

async function handle(req, res, pool, redis) {
  const path = new URL(req.url, 'http://catalog.invalid').pathname;

  if (PROBE_PATHS.has(path)) {
    await serveProbe(req, res, path, pool, redis);
    return;
  }

  const match = req.method === 'GET' ? DOMAIN_PATH.exec(path) : null;
  // An unmatched request is labeled "unmatched", never the raw path:
  // that is metricsmw's own rule and it keeps label cardinality bounded.
  const route = match ? DOMAIN_ROUTE : 'unmatched';

  requestsOffered.inc({ service: SERVICE, route });
  const start = process.hrtime.bigint();
  let status = 500;
  try {
    if (match) {
      status = await handleGetProduct(res, decodeURIComponent(match[1]), pool, redis);
    } else {
      status = writeText(res, 404, '404 page not found\n');
    }
  } catch (err) {
    // Deliberately NOT "store read failed": that message means Postgres
    // failed, and conformance.sh reads its absence as proof the cache
    // failure path never consulted Postgres. This branch is reachable
    // (GET /catalog/%zz throws URIError in decodeURIComponent), so
    // borrowing the store's message would make an unrelated bug look
    // like a read-through order violation.
    console.error(`${PROG}: ${req.method} ${path}: ${errText(err)}`);
    if (!res.headersSent) status = writeError(res, 500, `request failed: ${errText(err)}`);
  } finally {
    // Duration is observed for every request, served only for 2xx/3xx.
    requestDuration.observe({ service: SERVICE, route }, Number(process.hrtime.bigint() - start) / 1e9);
    if (status >= 200 && status < 400) requestsServed.inc({ service: SERVICE, route });
  }
}

// handleGetProduct is internal/domain/catalog.handleGet: Redis first,
// Postgres only on a miss (AD-7), the cache populated before responding,
// and a populate failure deliberately not failing the request.
async function handleGetProduct(res, id, pool, redis) {
  const key = cacheKey(id);

  let cached;
  try {
    cached = await redis.get(key);
  } catch (err) {
    // Postgres is not consulted: the read-through order is part of the
    // contract, not an optimisation.
    return writeError(res, 500, `cache read failed: ${errText(err)}`);
  }
  if (cached !== null && cached !== undefined) {
    // The cached string is returned verbatim, not re-encoded.
    return writeJSON(res, 200, cached, { 'X-Cache': 'hit' });
  }

  let row;
  try {
    const result = await pool.query('SELECT id, name, price_cents FROM products WHERE id = $1', [id]);
    row = result.rows[0];
  } catch (err) {
    return writeError(res, 500, `store read failed: ${errText(err)}`);
  }
  if (!row) {
    return writeError(res, 404, `product "${id}" not found`);
  }

  // price_cents is a BIGINT, which node-postgres hands back as a string;
  // Number() keeps the JSON body's shape identical to Go's int64 field.
  const encoded = JSON.stringify({ id: row.id, name: row.name, price_cents: Number(row.price_cents) });

  try {
    // No expiry, as in the Go service's Set.
    await redis.set(key, encoded);
  } catch (err) {
    console.error(`${PROG}: populate cache for ${key}: ${errText(err)}`);
  }

  return writeJSON(res, 200, encoded, { 'X-Cache': 'miss' });
}

async function serveProbe(req, res, path, pool, redis) {
  if (req.method !== 'GET') {
    res.writeHead(405, { Allow: 'GET', 'Content-Type': 'text/plain; charset=utf-8' });
    res.end('method not allowed\n');
    return;
  }
  switch (path) {
    case '/healthz':
      // Liveness only: "the process is up", no dependency checks and no
      // derived health judgement (AD-16).
      writeJSON(res, 200, JSON.stringify({ status: 'ok' }) + '\n');
      return;
    case '/readyz':
      await serveReadyz(res, pool, redis);
      return;
    case '/metrics':
      res.writeHead(200, { 'Content-Type': prom.register.contentType });
      res.end(await prom.register.metrics());
      return;
  }
}

// serveReadyz pings both dependencies, Postgres first, and reports 503
// naming the one that failed -- so Kubernetes pulls this pod out of the
// Service's endpoints without restarting a process that is not broken.
async function serveReadyz(res, pool, redis) {
  try {
    await withTimeout(pool.query('SELECT 1'), READINESS_TIMEOUT_MS, 'postgres ping');
  } catch (err) {
    writeText(res, 503, `postgres not reachable: ${errText(err)}\n`);
    return;
  }
  try {
    await withTimeout(redis.ping(), READINESS_TIMEOUT_MS, 'redis ping');
  } catch (err) {
    writeText(res, 503, `redis not reachable: ${errText(err)}\n`);
    return;
  }
  writeText(res, 200, 'ready');
}

main()
  .then(() => process.exit(0))
  .catch((err) => {
    console.error(`${PROG}: ${errText(err)}`);
    process.exit(1);
  });
