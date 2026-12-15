// Runs a server for the browser tests: setup with arguments only in a new
// data directory, then "service start" in the foreground. The data directory
// is removed when the server stops.
//
//   SECURE_HANDS_E2E_BIN=<binary> node e2e/serve.mjs <public URL>
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const bin = process.env.SECURE_HANDS_E2E_BIN;
const publicURL = process.argv[2];
if (!bin || !publicURL) {
    console.error('usage: SECURE_HANDS_E2E_BIN=<binary> node e2e/serve.mjs <public URL>');
    process.exit(2);
}

const dataDir = mkdtempSync(join(tmpdir(), 'secure-hands-e2e-'));
const removeDataDir = () => rmSync(dataDir, { recursive: true, force: true });

const setup = spawnSync(
    bin,
    [
        '--data-dir',
        dataDir,
        '-q',
        'setup',
        '--public-url',
        publicURL,
        '--exposure',
        'proxy',
        '--port',
        new URL(publicURL).port,
        '--no-admin',
        '-y',
    ],
    { stdio: 'inherit' }
);
if (setup.status !== 0) {
    removeDataDir();
    console.error(`setup failed with exit code ${setup.status}`);
    process.exit(1);
}

const server = spawn(bin, ['--data-dir', dataDir, 'service', 'start'], { stdio: 'inherit' });
for (const signal of ['SIGTERM', 'SIGINT']) {
    process.on(signal, () => server.kill('SIGTERM'));
}
server.on('exit', code => {
    removeDataDir();
    process.exit(code ?? 0);
});
