// www.murmur.afig.dev redirects to the same path and query on murmur.afig.dev (#1449).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import worker from '../www/worker.js';

test('www redirects to the site, keeping the path and query', async () => {
  for (const [from, to] of [
    ['https://www.murmur.afig.dev/', 'https://murmur.afig.dev/'],
    ['https://www.murmur.afig.dev/about/?a=1', 'https://murmur.afig.dev/about/?a=1'],
    ['http://www.murmur.afig.dev/setup.md', 'https://murmur.afig.dev/setup.md'],
  ]) {
    const res = await worker.fetch(new Request(from));
    assert.equal(res.status, 301, from);
    assert.equal(res.headers.get('Location'), to, from);
  }
});
