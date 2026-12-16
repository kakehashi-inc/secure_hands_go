// Reads of a file request link that several screens share.
import { apiFetch, type ApiResponse } from './client';
import { useQuery } from './query';
import type { FileRequest } from './types';

/** Returns the query key of the link id. */
export function requestKey(id: number): string {
    return `requests/${id}`;
}

/** Reads the link id with its ETag (GET /file-requests/{id}), or nothing while id is null. */
export function useFileRequest(id: number | null) {
    return useQuery<ApiResponse<FileRequest>>(id === null ? null : requestKey(id), () =>
        apiFetch<FileRequest>(`/file-requests/${id}`)
    );
}
