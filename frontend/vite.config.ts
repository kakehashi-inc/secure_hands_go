import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import thirdPartyLicenses from './plugins/third-party-licenses.ts';

// The lowest syntax the build emits: the minimum versions that Tailwind CSS v4
// needs. The supported browsers are newer; this only limits the transforms.
const targets = ['chrome111', 'edge111', 'firefox128', 'safari16.4', 'ios16.4'];

// Paths that the Go server answers itself. The development server passes them
// to a server started with the public URL http://127.0.0.1:5173.
const serverPaths =
    '^/(?:(?:api|dl|i|d|downloadFile|dh|h|hotlink)(?=[/?]|$)' +
    '|(?:healthz|manifest\\.webmanifest|robots\\.txt|legal/(?:LICENSE|NOTICE|THIRD_PARTY_LICENSES)\\.txt)(?=[?]|$))';

export default defineConfig({
    // Relative URLs: the server puts the base path in front of them in
    // index.html, and the CSS and JavaScript refer to each other relatively.
    base: './',
    plugins: [
        react(),
        tailwindcss(),
        // The input of the third-party license notices (tools/licensegen).
        thirdPartyLicenses({
            output: '.license-report.json',
            assetDirs: ['src/assets/fonts/material-icons'],
        }),
    ],
    build: {
        outDir: 'dist',
        emptyOutDir: true,
        target: targets,
        cssTarget: targets,
        // No data: URLs; every asset is a file of its own.
        assetsInlineLimit: 0,
    },
    server: {
        host: '127.0.0.1',
        port: 5173,
        strictPort: true,
        proxy: {
            [serverPaths]: { target: 'http://127.0.0.1:8080' },
        },
    },
    test: {
        environment: 'node',
        include: ['src/**/*.test.ts'],
        // Show console output of passing tests too (the translation coverage).
        silent: false,
    },
});
