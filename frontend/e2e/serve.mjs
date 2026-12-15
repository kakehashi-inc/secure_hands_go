// Runs a server for the browser tests: setup with arguments only in a new
// data directory, with the administrator of e2e/accounts.json, then "service
// start" in the foreground. The path of the data directory is written to
// secure-hands-e2e-<port>.datadir in the temporary directory for the tests
// that check its files. Both are removed when the server stops.
//
//   SECURE_HANDS_E2E_BIN=<binary> node e2e/serve.mjs <public URL>
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import accounts from './accounts.json' with { type: 'json' };

const ADMIN = accounts.admin;

const bin = process.env.SECURE_HANDS_E2E_BIN;
const publicURL = process.argv[2];
if (!bin || !publicURL) {
    console.error('usage: SECURE_HANDS_E2E_BIN=<binary> node e2e/serve.mjs <public URL>');
    process.exit(2);
}

const dataDir = mkdtempSync(join(tmpdir(), 'secure-hands-e2e-'));
const pointer = join(tmpdir(), `secure-hands-e2e-${new URL(publicURL).port}.datadir`);
writeFileSync(pointer, dataDir, { mode: 0o600 });
const removeDataDir = () => {
    rmSync(dataDir, { recursive: true, force: true });
    rmSync(pointer, { force: true });
};
const secretDir = mkdtempSync(join(tmpdir(), 'secure-hands-e2e-secret-'));
const passwordFile = join(secretDir, 'admin-password');
writeFileSync(passwordFile, `${ADMIN.password}\n`, { mode: 0o600 });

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
        '--admin-email',
        ADMIN.email,
        '--admin-display-name',
        ADMIN.displayName,
        '--admin-password-file',
        passwordFile,
        '--admin-language',
        'en',
        '-y',
    ],
    { stdio: 'inherit' }
);
rmSync(secretDir, { recursive: true, force: true });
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
