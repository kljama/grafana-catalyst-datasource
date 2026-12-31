// release.test.ts: runs steps of release.yml, the last one with a fake "gh", and
// the packaging of create_release.sh. Needs git, jq and zip (see README.md).
import { execFileSync } from 'child_process';
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'fs';
import { tmpdir } from 'os';
import { join } from 'path';

const ID = 'grafana-catalyst-datasource';

function stepScript(name: string): string {
  const lines = readFileSync(join(__dirname, '../.github/workflows/release.yml'), 'utf8').split('\n');
  const step = lines.findIndex((l) => l.includes(`- name: ${name}`));
  const run = lines.findIndex((l, i) => i > step && l.trim() === 'run: |');
  expect(step).toBeGreaterThan(0);
  expect(run).toBeGreaterThan(step);
  const indent = lines[run].indexOf('run:') + 2;
  const rest = lines.slice(run + 1);
  const end = rest.findIndex((l) => l.trim() !== '' && l.search(/\S/) < indent);
  return (end < 0 ? rest : rest.slice(0, end)).map((l) => l.slice(indent)).join('\n');
}

// The part of create_release.sh after the build.
function localPackaging(): string {
  const script = readFileSync(join(__dirname, '../create_release.sh'), 'utf8');
  const start = script.indexOf('mkdir "$STAGE/zip"');
  expect(start).toBeGreaterThan(0);
  return script.slice(start);
}

// Reads the Unix modes from the central directory of a zip.
function zipModes(file: string): Record<string, string> {
  const zip = readFileSync(file);
  const end = zip.lastIndexOf(Buffer.from('PK\x05\x06', 'latin1'));
  const modes: Record<string, string> = {};
  let at = zip.readUInt32LE(end + 16);
  for (let n = zip.readUInt16LE(end + 10); n > 0; n--) {
    const nameLength = zip.readUInt16LE(at + 28);
    const name = zip.toString('utf8', at + 46, at + 46 + nameLength);
    modes[name] = ((zip.readUInt32LE(at + 38) >>> 16) & 0o7777).toString(8);
    at += 46 + nameLength + zip.readUInt16LE(at + 30) + zip.readUInt16LE(at + 32);
  }
  return modes;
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
    const args = execFileSync('bash', ['-e', '-c', stepScript('Create GitHub release')], {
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

describe('modes in the zip', () => {
  const build = [
    'mkdir -p dist/img',
    `echo '{"id":"${ID}","info":{"version":"1.4.0"}}' > dist/plugin.json`,
    'echo x > dist/module.js',
    'echo x > dist/img/logo.svg',
    `echo x > dist/${ID}_linux_amd64`,
    `chmod +x dist/${ID}_linux_amd64`,
    'echo x > dist/go_plugin_build_manifest',
  ].join('\n');

  it.each([
    ['release.yml', '000'],
    ['release.yml', '022'],
    ['release.yml', '077'],
    ['create_release.sh', '000'],
    ['create_release.sh', '077'],
  ])('%s with umask %s', (script, umask) => {
    const dir = mkdtempSync(join(tmpdir(), 'package-'));
    const stage = join(dir, 'stage');
    mkdirSync(stage);
    const git = 'git init -q . && git -c user.name=t -c user.email=t@example.com -c commit.gpgsign=false commit -q --allow-empty -m t';
    const packaging = script === 'release.yml' ? stepScript('Package zip') : `set -euo pipefail\n${localPackaging()}`;
    execFileSync('bash', ['-e', '-c', `umask ${umask}\n${git}\n${build}\n${packaging}`], {
      cwd: dir,
      env: {
        NODE_ENV: 'test',
        PATH: process.env.PATH,
        GITHUB_REF_NAME: 'v1.4.0',
        GITHUB_OUTPUT: join(dir, 'output'),
        PLUGIN_ID: ID,
        STAGE: stage,
        ZIPNAME: `${ID}-1.4.0.zip`,
      },
      stdio: 'pipe',
    });
    expect(zipModes(join(dir, `${ID}-1.4.0.zip`))).toEqual({
      [`${ID}/`]: '755',
      [`${ID}/${ID}_linux_amd64`]: '755',
      [`${ID}/go_plugin_build_manifest`]: '644',
      [`${ID}/img/`]: '755',
      [`${ID}/img/logo.svg`]: '644',
      [`${ID}/module.js`]: '644',
      [`${ID}/plugin.json`]: '644',
    });
  });

  it.each([
    [`${ID}_linux_amd64`, 'backend for linux/amd64 is missing'],
    ['go_plugin_build_manifest', 'manifest is missing'],
  ])('release.yml stops without %s', (file, message) => {
    const dir = mkdtempSync(join(tmpdir(), 'package-'));
    const run = () =>
      execFileSync('bash', ['-e', '-c', `git init -q .\n${build}\nrm dist/${file}\n${stepScript('Package zip')}`], {
        cwd: dir,
        env: { NODE_ENV: 'test', PATH: process.env.PATH, GITHUB_REF_NAME: 'v1.4.0', GITHUB_OUTPUT: join(dir, 'output') },
        encoding: 'utf8',
        stdio: 'pipe',
      });
    let output = '';
    try {
      run();
    } catch (error) {
      output = (error as { stdout: string }).stdout;
    }
    expect(output).toContain(message);
  });
});
