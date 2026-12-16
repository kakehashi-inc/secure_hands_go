// Runs a server for the browser tests: setup with arguments only in a new
// data directory, with the administrator of e2e/accounts.json, then "service
// start" in the foreground. The path of the data directory is written to
// secure-hands-e2e-<port>.datadir in the temporary directory for the tests
// that check its files. With --smtp or --smtp-without-reset,
// tools/smtpsink (the binary of SECURE_HANDS_E2E_SMTPSINK_BIN) runs on a
// free port of 127.0.0.1 next to the server, which sends its mail there
// (smtp.security none), and the directory of the received messages is
// written to secure-hands-e2e-<port>.maildir; --smtp also offers password
// resets (security.password_reset_enabled), which --smtp-without-reset
// leaves off. Without either the server has no SMTP. All of them are
// removed when the server stops.
//
//   SECURE_HANDS_E2E_BIN=<binary> node e2e/serve.mjs <public URL>
//   SECURE_HANDS_E2E_BIN=<binary> SECURE_HANDS_E2E_SMTPSINK_BIN=<binary> node e2e/serve.mjs <public URL> --smtp|--smtp-without-reset
import { spawn, spawnSync } from 'node:child_process';
import { mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { createInterface } from 'node:readline';
import accounts from './accounts.json' with { type: 'json' };

const ADMIN = accounts.admin;

const bin = process.env.SECURE_HANDS_E2E_BIN;
const [publicURL, option] = process.argv.slice(2);
const SMTP_OPTIONS = ['--smtp', '--smtp-without-reset'];
const sinkBin = SMTP_OPTIONS.includes(option) ? process.env.SECURE_HANDS_E2E_SMTPSINK_BIN : '';
if (!bin || !publicURL || (option !== undefined && !SMTP_OPTIONS.includes(option)) || sinkBin === undefined) {
    console.error(
        'usage: SECURE_HANDS_E2E_BIN=<binary> [SECURE_HANDS_E2E_SMTPSINK_BIN=<binary>] node e2e/serve.mjs <public URL> [--smtp | --smtp-without-reset]'
    );
    process.exit(2);
}
const port = new URL(publicURL).port;

const dataDir = mkdtempSync(join(tmpdir(), 'secure-hands-e2e-'));
const pointer = join(tmpdir(), `secure-hands-e2e-${port}.datadir`);
writeFileSync(pointer, dataDir, { mode: 0o600 });
const mailDir = sinkBin ? mkdtempSync(join(tmpdir(), 'secure-hands-e2e-mail-')) : '';
const mailPointer = join(tmpdir(), `secure-hands-e2e-${port}.maildir`);
let sink = null;
const cleanUp = () => {
    sink?.kill('SIGTERM');
    rmSync(dataDir, { recursive: true, force: true });
    rmSync(pointer, { force: true });
    if (mailDir) {
        rmSync(mailDir, { recursive: true, force: true });
        rmSync(mailPointer, { force: true });
    }
};

/** Starts tools/smtpsink writing to mailDir and resolves to the address it listens on. */
function startSink() {
    return new Promise((resolve, reject) => {
        sink = spawn(sinkBin, ['-dir', mailDir, '-addr', '127.0.0.1:0'], { stdio: ['ignore', 'pipe', 'inherit'] });
        sink.on('error', reject);
        sink.on('exit', code => reject(new Error(`smtpsink exited with code ${code}`)));
        createInterface({ input: sink.stdout }).once('line', line => resolve(line.trim()));
    });
}

const smtpArgs = [];
if (sinkBin) {
    let address;
    try {
        address = await startSink();
    } catch (e) {
        cleanUp();
        console.error(`smtpsink failed: ${e.message}`);
        process.exit(1);
    }
    const sinkPort = new URL(`smtp://${address}`).port;
    writeFileSync(mailPointer, mailDir, { mode: 0o600 });
    smtpArgs.push(
        '--set',
        'smtp.host=127.0.0.1',
        '--set',
        `smtp.port=${sinkPort}`,
        '--set',
        'smtp.security=none',
        '--set',
        'smtp.from_address=noreply@example.test'
    );
    if (option === '--smtp') {
        smtpArgs.push('--set', 'security.password_reset_enabled=true');
    }
}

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
        port,
        '--admin-email',
        ADMIN.email,
        '--admin-display-name',
        ADMIN.displayName,
        '--admin-password-file',
        passwordFile,
        '--admin-language',
        'en',
        ...smtpArgs,
        '-y',
    ],
    { stdio: 'inherit' }
);
rmSync(secretDir, { recursive: true, force: true });
if (setup.status !== 0) {
    cleanUp();
    console.error(`setup failed with exit code ${setup.status}`);
    process.exit(1);
}

const server = spawn(bin, ['--data-dir', dataDir, 'service', 'start'], { stdio: 'inherit' });
for (const signal of ['SIGTERM', 'SIGINT']) {
    process.on(signal, () => server.kill('SIGTERM'));
}
server.on('exit', code => {
    cleanUp();
    process.exit(code ?? 0);
});
