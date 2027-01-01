# AI assistants (MCP)

An AI app that supports the [Model Context Protocol](https://modelcontextprotocol.io) can answer questions about your vehicles: what is due next, what a car cost this year, when something was last replaced.

It is **off** until an administrator turns it on, and it can only **read**.

## Before you turn it on

- **What the assistant reads leaves Drivestead.** With a cloud model, it goes to that company and may be stored there. With a model on your own hardware, it stays there.
- **Text in your records can try to steer an AI.** A note or an imported file could contain instructions. Drivestead's tools can't change or send anything, but if the same assistant also has tools for your mail, files or shell, keep their confirmation prompts on.
- **The key is a password.** Most apps store it in a plain settings file. Give it a short life and revoke it when you stop using the app.

## Turn it on

1. Sign in as an administrator and open **Admin → API & AI**.
2. Under **AI assistants**, click **Turn on AI assistants**.
3. Click **New assistant key**, choose the user it acts as and how long it lasts, and copy the key. It is shown once.

The address to give the app is shown on the same page: your `DRIVESTEAD_BASE_URL` followed by `/mcp`. Use exactly that host name, also from inside your own network. Other names and IP addresses are refused.

An assistant key works only here, not on the [REST API](API.md), and an API key doesn't work here. The two have separate switches.

## Set up your app

Replace the address and key with yours.

### Claude Code

```sh
claude mcp add --transport http --scope user drivestead https://drivestead.example.com/mcp \
  --header "Authorization: Bearer vet_..."
claude mcp list
```

### Gemini CLI

In `~/.gemini/settings.json`:

```json
{
  "mcpServers": {
    "drivestead": {
      "httpUrl": "https://drivestead.example.com/mcp",
      "headers": { "Authorization": "Bearer vet_..." }
    }
  }
}
```

Leave `trust` off. Gemini CLI only connects in folders you have marked as trusted.

### Codex CLI (OpenAI)

In `~/.codex/config.toml`, with the key in the environment variable it names:

```toml
[mcp_servers.drivestead]
url = "https://drivestead.example.com/mcp"
bearer_token_env_var = "DRIVESTEAD_KEY"
```

Not tested with Drivestead yet.

### Open WebUI, including Ollama models

Ollama only runs the model. An app such as Open WebUI makes the connection.

1. **Admin Settings → Integrations**, add one under **Connectors**.
2. **Type:** MCP (Streamable HTTP). **URL:** your `/mcp` address. **Auth:** Bearer, with the key.
3. In a chat, enable the tools. Pick a model that handles tool calls well; small ones often don't.

Everyone in Open WebUI who can use this connection sees the records of the key's user, so limit it with Open WebUI's access control.

### Other apps

Any MCP client that speaks Streamable HTTP and lets you set an `Authorization` header should work.

**Claude on the web and phone, ChatGPT and the Gemini app** don't take a key. They use [sign-in](#sign-in-for-cloud-apps).

## Sign-in for cloud apps

Instead of a key, the app sends you to Drivestead, where you approve it.

It needs an `https://` address that the app's servers can reach from the internet, which opens a few [public addresses](SETUP.md#inbound-for-hosted-ai-apps). Leave it off if you only use apps that take a key.

1. An administrator opens **Admin → API & AI**, turns on AI assistants, then clicks **Allow apps to sign in**.
2. In the AI app, add a connector (MCP server) with your `/mcp` address. Where the app asks, choose OAuth and let it register itself.
3. Your browser opens Drivestead. Sign in, check **where the page says your browser goes next**, confirm with your password or passkey, and choose **Allow**.

Each user approves their own apps, and an app sees what that user sees. Allow only a connection you started yourself: an app can call itself anything, and a link someone sends you can lead to the same page.

**Settings → Security → Connected apps** lists yours, and **Admin → API & AI** lists everyone's. **Disconnect** takes effect on the next request. Changing or resetting your password or two-factor settings, **Sign out other devices**, being disabled and restoring a backup disconnect too. Turning the switch off pauses apps without removing them. Turning AI assistants off also turns app sign-in off, and it stays off until you allow apps again. A connection ends after 90 days without use, and after a year at the latest.

Tested with Claude and with the official MCP library for Python. Not yet tested with ChatGPT or the Gemini app.

## What the assistant can see

| Tool | Gives |
|---|---|
| `list_vehicles` | Year, make, model, odometer, fuel economy |
| `get_upcoming_service` | Open scheduled services, due dates and odometer |
| `get_costs` | Totals between two dates, per vehicle, with maintenance and repairs apart |
| `list_fill_ups` | Date, odometer, volume, price, station, notes |
| `list_service_records` | Date, odometer, service, maintenance or repair, cost, shop, parts, notes |
| `list_upgrades` | Name, cost, status, dates, notes |
| `list_expenses` | Date, category, amount, vendor, notes |
| `list_warranties` | What is covered and until when |

It sees what the key's user sees, including vehicles shared with them. It never gets documents, photos, receipts, VINs, plates, purchase price or date, other people's user names, or anything about accounts and administration.

## Limits and records

- Lists return 25 rows at a time, 100 at most. Long text is cut.
- Each key is limited in how fast it can ask.
- The audit log notes which key used which tool on which vehicle, at most once every 10 minutes for each, without the data.
- Turning AI assistants off, revoking the key or disabling the user takes effect on the next request. Changing a password does not revoke keys (it does disconnect signed-in apps).

## If it doesn't connect

- **403 "turned off":** switch it on in **Admin → API & AI**.
- **403 "use the address":** the app is using another host name than `DRIVESTEAD_BASE_URL`, or your reverse proxy doesn't pass the `Host` header on.
- **401:** the key is wrong, expired or revoked, or it is an API key.
- **429:** too many requests or failed attempts. Wait, up to 15 minutes after failed attempts.
- **A challenge or block page:** bot protection or a country rule in front of your server is stopping the app. Allow `/mcp` for it.
