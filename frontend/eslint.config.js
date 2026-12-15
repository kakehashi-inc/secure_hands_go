import js from '@eslint/js';
import reactHooks from 'eslint-plugin-react-hooks';
import globals from 'globals';
import tseslint from 'typescript-eslint';

// Date and time are shown only through src/i18n/format.ts. Without type
// information the rules match by name, so every value uses String(x) instead
// of x.toString() as well.
const dateDisplayRules = {
    'no-restricted-properties': [
        'error',
        ...[
            'toLocaleString',
            'toLocaleDateString',
            'toLocaleTimeString',
            'getFullYear',
            'getMonth',
            'getDate',
            'getDay',
            'getHours',
            'getMinutes',
            'getSeconds',
            'getTimezoneOffset',
            'toDateString',
            'toTimeString',
        ].map(property => ({ property, message: 'Show dates and times with src/i18n/format.ts.' })),
        ...['DateTimeFormat', 'RelativeTimeFormat', 'DurationFormat'].map(property => ({
            object: 'Intl',
            property,
            message: 'Show dates and times with src/i18n/format.ts.',
        })),
    ],
    'no-restricted-syntax': [
        'error',
        {
            selector: "CallExpression[callee.property.name='toString'][arguments.length=0]",
            message: 'Use String(x).',
        },
        {
            selector: "CallExpression[callee.name='Date']",
            message: 'Date() without new returns local time text; use new Date() and src/i18n/format.ts.',
        },
    ],
};

export default tseslint.config(
    // src/api/schema.d.ts is written by yarn gen:api from Documents/openapi.json.
    { ignores: ['dist/', 'node_modules/', 'test-results/', 'playwright-report/', '.yarn/', 'src/api/schema.d.ts'] },
    js.configs.recommended,
    {
        files: ['**/*.{ts,tsx}'],
        extends: [tseslint.configs.recommended],
    },
    {
        files: ['src/**/*.{ts,tsx}'],
        extends: [reactHooks.configs.flat.recommended],
        languageOptions: { globals: globals.browser },
    },
    {
        files: ['src/**/*.{ts,tsx}'],
        ignores: ['src/i18n/format.ts'],
        rules: dateDisplayRules,
    },
    {
        // Runs before the bundle in every browser, including the ones that
        // cannot run the bundle: ES5 syntax only.
        files: ['public/boot/**/*.js'],
        languageOptions: { ecmaVersion: 5, sourceType: 'script', globals: globals.browser },
    },
    {
        files: ['public/_sw/**/*.js'],
        languageOptions: { sourceType: 'script', globals: globals.serviceworker },
    },
    {
        files: ['*.{js,mjs,ts}', 'plugins/**/*.ts', 'e2e/**/*.{ts,mjs}'],
        languageOptions: { globals: globals.node },
    }
);
