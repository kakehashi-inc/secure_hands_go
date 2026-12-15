// The check of the download Service Worker on the download page, shown only
// with the address fragment #sw-probe: it registers the worker under the
// page's Content-Security-Policy and Trusted Types, and saves 1 MiB of fixed
// test data through it.
import { useEffect, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { registerDownloadWorker, saveThroughWorker, type ChunkSource } from './downloadWorker';

/** The size of the test data. */
export const PROBE_SIZE = 1024 * 1024;

const PROBE_CHUNK = 64 * 1024;

/** The test data in chunks: byte i is i modulo 251. */
function probeSource(): ChunkSource {
    let offset = 0;
    return {
        async next() {
            if (offset >= PROBE_SIZE) {
                return null;
            }
            const chunk = new Uint8Array(Math.min(PROBE_CHUNK, PROBE_SIZE - offset));
            for (let i = 0; i < chunk.length; i++) {
                chunk[i] = (offset + i) % 251;
            }
            offset += chunk.length;
            return chunk.buffer;
        },
        cancel() {
            offset = PROBE_SIZE;
        },
    };
}

type WorkerState = 'registering' | 'activated' | 'unavailable';
type SaveState = 'idle' | 'saving' | 'saved' | 'failed';

export function SwProbe() {
    const { t } = useTranslation();
    const [reg, setReg] = useState<ServiceWorkerRegistration | null>(null);
    const [state, setState] = useState<WorkerState>('registering');
    const [save, setSave] = useState<SaveState>('idle');

    useEffect(() => {
        let active = true;
        void registerDownloadWorker().then(r => {
            if (active) {
                setReg(r);
                setState(r === null ? 'unavailable' : 'activated');
            }
        });
        return () => {
            active = false;
        };
    }, []);

    const onSave = (): void => {
        if (reg === null) {
            return;
        }
        setSave('saving');
        saveThroughWorker(reg, { filename: 'sw-probe.bin', size: PROBE_SIZE }, probeSource()).then(
            () => setSave('saved'),
            (e: unknown) => {
                console.error('saving the test data failed', e);
                setSave('failed');
            }
        );
    };

    return (
        <section aria-labelledby='sw-probe-title' className='mt-8 rounded-lg border border-line bg-surface p-4'>
            <h2 id='sw-probe-title' className='text-base font-semibold'>
                {t('swProbe.title')}
            </h2>
            <p role='status' data-sw-state={state} className='mt-2 text-sm text-muted'>
                {t(`swProbe.${state}`)}
            </p>
            {reg !== null && (
                <p data-sw-scope={reg.scope} className='mt-1 break-all text-sm text-muted'>
                    {reg.scope}
                </p>
            )}
            <button
                type='button'
                onClick={onSave}
                disabled={reg === null || save === 'saving'}
                className='mt-4 rounded-md bg-accent px-4 py-2 text-sm font-medium text-accent-contrast hover:bg-accent-hover focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent disabled:opacity-50'
            >
                {t('swProbe.save')}
            </button>
            {(save === 'saved' || save === 'failed') && (
                <p role='status' data-sw-save={save} className='mt-2 text-sm'>
                    {t(`swProbe.${save}`)}
                </p>
            )}
        </section>
    );
}
