import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { api } from '../../api/client';
import { setQueryData } from '../../api/query';
import type { Me, MeUpdate } from '../../api/types';
import { errorMessage, fieldErrors } from '../../lib/errors';

/** The rows of the personal settings that save by themselves. */
export type SavedRow = 'name' | 'theme' | 'language' | 'timezone' | 'chips' | 'shortcuts';

/** The result of the last save, and the row that it belongs to. */
export type SaveState = { row: SavedRow; error: string | null } | null;

/** Saves changes of the signed-in user and reports the result at the row that changed. */
export function useMeSaver() {
    const { t } = useTranslation();
    const [state, setState] = useState<SaveState>(null);
    /** Runs a save of row that answers with the changed user; resolves with whether it succeeded. */
    const run = async (row: SavedRow, request: () => Promise<Me>): Promise<boolean> => {
        try {
            setQueryData('me', await request());
            setState({ row, error: null });
            return true;
        } catch (e) {
            setState({ row, error: Object.values(fieldErrors(t, e))[0] ?? errorMessage(t, e) });
            return false;
        }
    };
    /** Saves patch, a change of row. */
    const save = (row: SavedRow, patch: MeUpdate) => run(row, () => api<Me>('/me', { method: 'PATCH', body: patch }));
    return { state, run, save };
}

/** Whether row was just saved, or why it was not. */
export function SaveNote({ state, row }: { state: SaveState; row: SavedRow }) {
    const { t } = useTranslation();
    const own = state?.row === row ? state : null;
    return (
        <>
            <span role='status' className='text-sm font-medium text-success'>
                {own !== null && own.error === null ? t('preferences.saved') : ''}
            </span>
            {own !== null && own.error !== null && (
                <span role='alert' className='text-sm font-medium text-danger'>
                    {own.error}
                </span>
            )}
        </>
    );
}
