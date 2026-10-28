import prettier from "eslint-config-prettier";
import { fileURLToPath } from "node:url";
import { includeIgnoreFile } from "@eslint/compat";
import js from "@eslint/js";
import sonarjs from "eslint-plugin-sonarjs";
import svelte from "eslint-plugin-svelte";
import { defineConfig } from "eslint/config";
import globals from "globals";
import ts from "typescript-eslint";
import { loadConfig } from "@sveltejs/load-config";

const svelteConfig = (await loadConfig("./", { traverse: false }))?.config;

const gitignorePath = fileURLToPath(new URL("./.gitignore", import.meta.url));

const sonarRules = {
    "sonarjs/cognitive-complexity": ["error", 12],
    "sonarjs/no-duplicated-branches": "error",
    "sonarjs/no-all-duplicated-branches": "error",
    "sonarjs/no-identical-conditions": "error",
    "sonarjs/no-identical-expressions": "error",
    "sonarjs/no-identical-functions": "error",
    "sonarjs/no-collapsible-if": "error",
    "sonarjs/no-inverted-boolean-check": "error",
    "sonarjs/no-redundant-boolean": "error",
    "sonarjs/no-useless-catch": "error",
};

export default defineConfig(
    includeIgnoreFile(gitignorePath),
    js.configs.recommended,
    ...ts.configs.recommended,
    ...svelte.configs.recommended,
    prettier,
    ...svelte.configs.prettier,
    {
        ignores: [
            "**/*.config.*",
            "**/*.cjs",
            ".svelte-kit/**",
            "build/**",
            "node_modules/**",
            "static/**",
        ],
    },
    {
        languageOptions: {
            globals: { ...globals.browser, ...globals.node },
        },
        plugins: {
            sonarjs,
        },
        rules: {
            // typescript-eslint strongly recommend that you do not use the no-undef lint rule on TypeScript projects.
            // see: https://typescript-eslint.io/troubleshooting/faqs/eslint/#i-get-errors-from-the-no-undef-rule-about-global-variables-not-being-defined-even-though-there-are-no-typescript-errors
            "no-undef": "off",
            "@typescript-eslint/no-explicit-any": "error",
            "svelte/no-navigation-without-resolve": "off",
            ...sonarRules,
        },
    },
    {
        files: ["**/*.svelte", "**/*.svelte.ts", "**/*.svelte.js"],
        languageOptions: {
            parserOptions: {
                projectService: true,
                extraFileExtensions: [".svelte"],
                parser: ts.parser,
                svelteConfig,
            },
        },
        rules: {
            "@typescript-eslint/no-deprecated": "error",
        },
    },
);
