# ResumeMaxxer web

The Vite app uses React, TypeScript and TanStack Query. Run these commands from
`web/` with Node.js 22.12+ and npm.

```sh
npm ci
npm run dev
```

Run `npm run build` to type-check and build the app, and `npm run lint` to lint it.

The app uses in-memory jobs from `src/jobs.ts`. Reloading resets all changes.
Save a job to reveal its stage picker. Choose Applied to move it to Applications
or Untracked to remove it from tracking.

Sign-in uses Clerk. Copy `web/.env.example` to `web/.env.local` and set the publishable key before running Vite. See [account setup](../plans/06-unified-users/README.md) for the backend and Telegram callback.

Timestamps, match levels and resume states remain examples. Apply, PDF and Overleaf show preview messages.
