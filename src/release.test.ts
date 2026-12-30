// release.test.ts: runs the last step of release.yml with a fake "gh".
import { execFileSync } from 'child_process';
import { chmodSync, mkdtempSync, readFileSync, writeFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';

function releaseScript(): string {
  const lines = readFileSync(join(__dirname, '../.github/workflows/release.yml'), 'utf8').split('\n');
  const step = lines.findIndex((l) => l.includes('- name: Create GitHub release'));
  const run = lines.findIndex((l, i) => i > step && l.trim() === 'run: |');
  expect(step).toBeGreaterThan(0);
  expect(run).toBeGreaterThan(step);
  const indent = lines[run].indexOf('run:') + 2;
  const rest = lines.slice(run + 1);
  const end = rest.findIndex((l) => l.trim() !== '' && l.search(/\S/) < indent);
  return (end < 0 ? rest : rest.slice(0, end)).map((l) => l.slice(indent)).join('\n');
}

describe('release workflow', () => {
  it.each([
    ['v1.4.0', false],
    ['v1.4.0-rc.1', true],
    ['v2.0.0-0', true],
  ])('tag %s: prerelease = %s', (tag, prerelease) => {
    const dir = mkdtempSync(join(tmpdir(), 'release-'));
    writeFileSync(join(dir, 'gh'), '#!/bin/bash\nprintf "%s\\n" "$@"\n');
    chmodSync(join(dir, 'gh'), 0o755);
    // GitHub runs a step with "bash -e".
    const args = execFileSync('bash', ['-e', '-c', releaseScript()], {
      cwd: dir,
      env: { NODE_ENV: 'test', PATH: `${dir}:${process.env.PATH}`, GITHUB_REF_NAME: tag, GITHUB_REPOSITORY: 'o/r', ARCHIVE: 'p.zip' },
      encoding: 'utf8',
    })
      .trim()
      .split('\n');
    expect(args.slice(0, 3)).toEqual(['release', 'create', tag]);
    expect(args.slice(-3)).toEqual(['p.zip', 'p.zip.sha256', 'p.zip.sha1']);
    expect(args.includes('--prerelease')).toBe(prerelease);
    expect(args).not.toContain('');
  });
});
