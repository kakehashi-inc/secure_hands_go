// Reads of the site values that every screen may use.
import { api } from './client';
import { useQuery } from './query';
import type { SystemConfig } from './types';

/** Reads the site values of the screens (GET /system/config). */
export function useSystemConfig() {
    return useQuery<SystemConfig>('system/config', () => api<SystemConfig>('/system/config'));
}
