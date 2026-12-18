import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import test from 'node:test';

test('CI only lints workflow and release metadata', async () => {
  const workflow = await readFile(new URL('./ci.yml', import.meta.url), 'utf8');
  assert.match(workflow, /make release-workflow-check/);
  assert.doesNotMatch(workflow, /go test|make check|npm ci|playwright|npm run build|govulncheck/);
});
