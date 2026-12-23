# Using Afterlife from other programs

The dashboard is an ordinary program that talks to Afterlife over HTTP and JSON. Yours
can do the same: switch things from a script, or show them in another dashboard.

This interface may still change before version 1. If you build something on it,
[say so](https://github.com/Aujasyarajput18/afterlife/issues), and it will change less.

## Getting in

On the computer that runs Afterlife, no key is needed. From other devices at home, send
the key with every request. ([How to see it](setup.md#using-it-from-your-phone))

```sh
curl http://127.0.0.1:5252/api/state
curl -H "Authorization: Bearer $KEY" http://192.168.1.10:5252/api/state
```

Three rules apply to everybody, because websites try to reach devices at home through
the browsers of their visitors:

- Requests that change something need `Content-Type: application/json`, even if there
  is nothing to say. (`application/yaml` for a pack.)
- The computer has to be called by its address, by `localhost`, or by a name that
  `--names` has introduced.
- After a wrong key, a device has to wait for a second.

When something goes wrong, the answer has a fitting status and a sentence for people:

```json
{ "error": "this dashboard needs its key" }
```

## Switching something

```sh
curl -X POST http://127.0.0.1:5252/api/gadgets/3741966c232b/set \
  -H "Content-Type: application/json" \
  -d '{"control":"power","value":"on"}'
```

| Control | Values |
| --- | --- |
| `power` | `on`, `off` |
| `brightness` | `0` to `100` |
| `temperature` | `0` (warmest) to `100` (coldest) |
| `color` | `#rrggbb` |

Values are always text. This only works while Afterlife is in charge of the gadget. As
long as its company is there, use the company's app.

`{"ok":true}` means that the command is on its way. Whether the gadget did it, you see in
`is` and `result` a moment later.

## Watching

`GET /api/events` is a stream of
[server-sent events](https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events).
Every event is the whole state, the same as from `GET /api/state`. One comes whenever
something has changed.

```sh
curl -N http://127.0.0.1:5252/api/events
```

The most useful parts of a gadget:

| Field | Meaning |
| --- | --- |
| `id`, `name`, `kind`, `address` | |
| `can` | The controls that Afterlife can change. |
| `is` | What the gadget says about itself: `{"power":"on","brightness":"80"}` |
| `want` | What it was last asked to be. |
| `result` | How the last command for each control went: `done` or `failed` |
| `online` | Is it connected? |
| `charge` | Who answers it right now: `company`, `afterlife` or `nobody` |
| `gone` | Since when the company has not looked after it, or `null`. |
| `trying` | The company can be reached again, and has a chance to show that it is back. |
| `parted` | It was gone for more than two weeks. Only the owner can give the gadget back now. |
| `mode` | What the owner has chosen, see below. |
| `verdict` | What a lesson came to: `ready`, `partly`, `unsure`, `nothing` (repeat it) or `no` (can't be rescued) |
| `tested` | The last shutdown drill. |

## Everything else

All of these begin with `/api/gadgets`.

| Request | What it does |
| --- | --- |
| `POST` | Looks after a new gadget: `{"name":"Lamp","brand":"Glowbert","model":"Color Bulb","kind":"bulb","address":"192.168.1.23","controls":["power","brightness"]}` |
| `GET /{id}` | One gadget. |
| `PATCH /{id}` | Changes its `name`, `brand`, `model` or `address`. What you leave out stays as it is. |
| `DELETE /{id}` | Forgets it, with everything that was learned from it. |
| `POST /{id}/mode` | `{"mode":"standby"}` takes over when the company is gone, `local` takes over now and for good, `watch` only passes everything on, `off` keeps out of it. |
| `POST /{id}/lesson` | `{"do":"start"}`, then for each step `{"do":"did","step":3}` or `{"do":"skip","step":3}`. If the owner chose something else, add `"value":"45"`. `finish` ends it early, `cancel` throws it away. |
| `POST /{id}/drill` | `{"do":"start"}`, then `{"do":"saw","worked":{"power":true}}`. `stop` ends it. |
| `POST /{id}/hunt` | Looks for the port of a gadget that can't be heard. |
| `POST /{id}/borrow` | `{"pack":"…"}` uses a pack that Afterlife already has. `match` in the state suggests one. |
| `PUT /{id}/pack` | Uses the rescue pack in the body. If it mentions addresses that don't belong to the company, the answer is 422 with a list of them. `?sure=yes` uses it anyway. |
| `GET /{id}/pack.yaml` | Its rescue pack. |
| `GET /{id}/lesson.alrec` | The recording of its last lesson. **It can contain passwords.** |
| `GET /{id}/lines?after=0` | What was said lately. Send the last `n` you have seen as `after`. |
| `GET /{id}/learned` | The pack in plain words. |
| `GET /{id}/exam` | Every message of the hidden test. |
| `GET /{id}/conversation` | The lesson, message by message. |
| `GET /{id}/share` | What to check before sharing the pack. |
