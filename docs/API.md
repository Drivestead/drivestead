# API

Drivestead has a REST API for scripts, home automation and AI assistants. The full description is an OpenAPI 3.1 document served by the app at `<DRIVESTEAD_BASE_URL>/api/openapi.yaml`. The source is [`internal/app/openapi.yaml`](../internal/app/openapi.yaml).

AI apps that support MCP have their own, read-only way in: see [AI assistants](AI-ASSISTANTS.md).

## Enabling access

1. Sign in as an administrator and open **Admin → API & AI**.
2. Click **Turn on API access**.
3. Click **New key** and set:
   - **Name:** what will use the key.
   - **Acts as user:** the key sees only that user's data: their own vehicles, plus any an admin has shared with them, at the same level (view only or log).
   - **Access:** read only, or read and write.
   - **Expiry:** at most one year.
4. Copy the key. It is shown once.

Keys can be revoked at any time. Turning the API off blocks all keys immediately.

## Using a key

```sh
KEY=vet_abcd1234_...
BASE=https://drivestead.example.com

curl -s -H "Authorization: Bearer $KEY" $BASE/api/vehicles
curl -s -H "Authorization: Bearer $KEY" $BASE/api/dashboard
curl -s -H "Authorization: Bearer $KEY" $BASE/api/reminders

# Log a fill-up (write key). Any two of volume / price_per_unit / total_cost.
curl -s -X POST -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"filled_at": 1766000000, "odometer": 42150, "volume": 11.2, "price_per_unit": 3.199, "volume_unit": "gal_us", "is_full": true}' \
  $BASE/api/vehicles/1/fuel
```

A fill-up is refused with `422` and `warnings` when something looks wrong: `code: "odometer_confirm"` for the odometer or trip distance, `code: "total_confirm"` for a total that doesn't match volume x price by more than rounding. Show the warnings, then resend with `confirm_odometer: true`, `confirm_total: true` or both to save the values as they are.

## Notes for AI assistants

- Start with `GET /api/me` for units and currency. Then use `GET /api/dashboard` for a summary and `GET /api/reminders` for due maintenance.
- `GET /api/documents` lists vehicle documents (registration, insurance, inspection) with `status` and `days_remaining` until expiry. Document files can hold personal data, so give a key only to clients you trust with it.
- Other ownership costs (insurance, registration, tolls, loan payments) are under `/api/vehicles/{id}/expenses`; their categories come from `/api/expense-categories`. Dashboard cost per distance includes them.
- For figures over a period, `GET /api/reports` lists saved reports, and `GET /api/reports/{id}/runs` and `GET /api/report-runs/{id}` return generated ones.
- `GET /api/insights/year` and `GET /api/insights/fuel-prices` give a year summary (with spending by month) and prices by station (with the average price by month). `GET /api/vehicles/{id}/history.pdf` returns a maintenance history.
- Values ending in `_cents` are integer cents. `economy` is in the user's `economy_unit`.
- Give assistants **read-only** keys unless they must log entries.
- Keys can't reach account, session or admin endpoints.
- Check each vehicle's `access` field. On a shared vehicle with `log` access a key can add fill-ups and service records and change only the entries its user created (`can_edit`). Other changes return `403` with `code: "vehicle_access"`.
