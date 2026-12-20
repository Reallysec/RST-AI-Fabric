# Console

React, TypeScript, Vite and Tailwind CSS; the components in `src/components` are copied in with the shadcn CLI.

```bash
pnpm install
pnpm dev        # proxies /api and /v1 to the gateway on :8080
pnpm test       # unit tests
pnpm e2e        # Playwright, see playwright.config.ts
```

Texts are in `src/lib/i18n` (Chinese and English, the same keys in both). `src/ee-registry.ts` is where the enterprise
edition adds its parts; without `src/ee` the console is the community edition.
