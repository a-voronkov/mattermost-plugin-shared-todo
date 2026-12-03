import react from 'eslint-plugin-react';
import reactHooks from 'eslint-plugin-react-hooks';
import tseslint from 'typescript-eslint';

export default [
    {ignores: ['dist/**', 'node_modules/**']},
    ...tseslint.configs.recommended,
    {
        // Node build and test configuration: CommonJS by necessity.
        files: ['**/*.cjs'],
        languageOptions: {
            sourceType: 'commonjs',
            globals: {require: 'readonly', module: 'writable', __dirname: 'readonly', process: 'readonly'},
        },
        rules: {'@typescript-eslint/no-require-imports': 'off'},
    },
    {
        files: ['**/*.{ts,tsx}'],
        languageOptions: {
            parser: tseslint.parser,
            parserOptions: {ecmaFeatures: {jsx: true}, sourceType: 'module'},
            globals: {
                document: 'readonly',
                fetch: 'readonly',
                window: 'readonly',
                localStorage: 'readonly',
                setTimeout: 'readonly',
                clearTimeout: 'readonly',
                URL: 'readonly',
                __PLUGIN_ID__: 'readonly',
                __PLUGIN_VERSION__: 'readonly',
                describe: 'readonly',
                expect: 'readonly',
                it: 'readonly',
                jest: 'readonly',
                beforeEach: 'readonly',
                afterEach: 'readonly'
            },
        },
        plugins: {
            react,
            'react-hooks': reactHooks,
        },
        rules: {
            ...react.configs.recommended.rules,
            '@typescript-eslint/no-explicit-any': 'off',
            '@typescript-eslint/no-unused-vars': ['error', {argsIgnorePattern: '^_', varsIgnorePattern: '^_'}],
            'react/react-in-jsx-scope': 'error',
            'react/prop-types': 'off',
            'react-hooks/rules-of-hooks': 'error',
            'react-hooks/exhaustive-deps': 'error',
        },
        settings: {react: {version: 'detect'}},
    },
];
