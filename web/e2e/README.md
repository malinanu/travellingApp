# Panel layout check

Opens every admin and vendor page at two phone and four tablet sizes (iPad
and Android tablet widths, portrait and landscape), as a touch screen, and
fails when a page scrolls sideways, a control sits past the right edge, or a
control takes a tap smaller than 44px (checkboxes: 20px). CI runs it on every
pull request (`Panels on phones and tablets` in server-web-ci.yml).

The API is replayed from `fixtures/<app>.json`, so it needs no server or
database. A page whose call has no fixture shows its error state and is
still checked; the run lists those calls.

## Run it

```sh
cd web
NEXT_PUBLIC_API_URL=http://localhost:8881 npm run build -w admin
npx -w admin next start -p 3001 &
cd e2e && npm ci && npx playwright install chromium
node panel-layout.mjs --app admin --base http://localhost:3001 --shots shots
```

Same for the vendor panel on port 3000 with `--app vendor`. `--pages /,/users`
checks a few pages only.

## Record new fixtures

When a page starts calling a new endpoint, record against a local API
seeded with demo data (never production), signed in as the demo admin or
vendor:

```sh
node panel-layout.mjs --app admin --base http://localhost:3001 --record --token <token>
```

New pages go in `pages.json`.
