import { describe, expect, it } from 'vitest';
import { ApiError } from '../api/client';
import { e2eLossOf } from './E2ELossConfirm';

describe('e2eLossOf', () => {
    it('reads the counts of a loss that needs a confirmation', () => {
        const err = new ApiError(409, 'state_conflict', {
            reason: 'e2e_loss_not_accepted',
            files: 2,
            received_files: 5,
        });
        expect(e2eLossOf(err)).toEqual({ files: 2, receivedFiles: 5 });
    });

    it('ignores other errors', () => {
        expect(e2eLossOf(new ApiError(409, 'state_conflict', { reason: 'last_key_holder' }))).toBeNull();
        expect(e2eLossOf(new Error('x'))).toBeNull();
    });
});
