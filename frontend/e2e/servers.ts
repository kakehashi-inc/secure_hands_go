// The servers of the browser tests, all of the same build (e2e/serve.mjs).

/** The server at the root of the origin that sends its mail to tools/smtpsink and offers password resets. */
export const ROOT_URL = 'http://127.0.0.1:18080';

/** The server under the base path /share without SMTP. */
export const SUBPATH_URL = 'http://127.0.0.1:18081/share';

/** The server at the root of the origin that sends its mail to tools/smtpsink with password resets turned off. */
export const NO_RESET_URL = 'http://127.0.0.1:18082';
