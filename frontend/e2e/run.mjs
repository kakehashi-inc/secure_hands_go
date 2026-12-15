// Runs "playwright test" with the arguments given while holding the lock file
// .e2e-run.lock in the frontend directory. A second run in the same working
// tree stops before Playwright clears the output directory (test-results) of
// the first one or starts its servers on the same ports. A lock whose process
// no longer runs is taken over.
//
//   node e2e/run.mjs [arguments of playwright test]
import { spawn } from 'node:child_process';
import { closeSync, openSync, readFileSync, rmSync, writeSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const frontend = join(dirname(fileURLToPath(import.meta.url)), '..');
const lockFile = join(frontend, '.e2e-run.lock');

/** Reports whether the process pid runs (also when it belongs to another user). */
function running(pid) {
    try {
        process.kill(pid, 0);
        return true;
    } catch (e) {
        return e.code === 'EPERM';
    }
}

/**
 * Creates the lock file with the id of this process and returns 0. When
 * another running process holds the lock, returns its id instead, and NaN
 * when the lock file holds no id.
 */
function takeLock() {
    for (;;) {
        try {
            const fd = openSync(lockFile, 'wx', 0o600);
            writeSync(fd, `${process.pid}\n`);
            closeSync(fd);
            return 0;
        } catch (e) {
            if (e.code !== 'EEXIST') {
                throw e;
            }
        }
        let text;
        try {
            text = readFileSync(lockFile, 'utf8');
        } catch (e) {
            if (e.code === 'ENOENT') {
                continue;
            }
            throw e;
        }
        const holder = Number.parseInt(text, 10);
        if (!Number.isInteger(holder) || holder <= 0 || running(holder)) {
            return holder;
        }
        rmSync(lockFile, { force: true });
    }
}

const holder = takeLock();
if (holder !== 0) {
    console.error(
        Number.isNaN(holder)
            ? `the lock file ${lockFile} holds no process id; remove it when no browser test run is active`
            : `another browser test run (process ${holder}) is using ${frontend}; wait until it finishes, or remove ${lockFile} when that process is not one`
    );
    process.exit(1);
}

const cli = createRequire(import.meta.url).resolve('@playwright/test/cli');
const child = spawn(process.execPath, [cli, 'test', ...process.argv.slice(2)], { cwd: frontend, stdio: 'inherit' });
// Playwright receives the interrupt of the terminal itself and stops its
// servers; a termination is passed on to it.
process.on('SIGINT', () => {});
process.on('SIGTERM', () => child.kill('SIGTERM'));
child.on('exit', code => {
    rmSync(lockFile, { force: true });
    process.exit(code ?? 1);
});
