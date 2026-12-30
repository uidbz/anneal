# The phone PWA

`assets/pwa/` is a dependency-free progressive web app that talks the
[wire protocol](PROTOCOL.md) directly to `anneald`: streaming chat,
approval cards, session switching, queue state, and voice dictation /
read-aloud via the Web Speech API. It exists so a phone can drive the
agent without installing anything; `anneal-gateway` (GATEWAY.md) covers
the push-notification side for when the page is closed.

## What it speaks

One WebSocket to the anneald `/ws` endpoint, exactly like
`anneal-headless -server`:

- `hello` with the server's token, then the normal state replay;
- `agent.send {text, queue:true, ref:"pwa"}` for messages;
- `agent.interrupt`, `perm.respond`, `sessions.list/open/new`,
  `run.status`, `server.info`, `queue.list`;
- it renders the raw bus events (`text.delta`, `tool.start`,
  `perm.request`, …) and ignores unknown event types by design.

There is no server-side component: the PWA is static files. The token is
entered once in the app's settings and kept in the device's
`localStorage` only.

## Deploying

The app is served as static files behind the same reverse proxy that
fronts `anneald`, on a path, so the WebSocket stays same-origin:

```caddy
anneal.example.net {
	handle_path /app/* {
		root * /srv/anneal-app
		file_server
	}
	handle {
		reverse_proxy 127.0.0.1:7777   # anneald; TLS + WS upgrade here
	}
}
```

Copy `assets/pwa/*` to the document root (`/srv/anneal-app` above), bump
`VERSION` in `sw.js`, and reload the proxy. The service worker caches the
app shell only; the WebSocket never passes through it.

`anneald` must listen on an address the proxy can reach and must have a
token configured (`server.auth_token_env`): without a token it refuses
non-loopback binds, and with one, every client — including the PWA —
presents it in the hello.

## Voice

- Dictation uses `SpeechRecognition` (Chrome/Android: works; the browser
  may route audio through its cloud service, so it needs internet).
- Read-aloud uses `speechSynthesis`; enable "Auto-speak finished replies"
  in settings. Code blocks are replaced with "(code block)" before
  speaking.

## Testing

`node testing/pwa-protocol-test.js [ws-url] [token]` (or point it at any
`anneald`) exercises the exact frame shapes the app uses: hello, RPC
round-trips, one `agent.send`, and the event stream until `run.finished`.