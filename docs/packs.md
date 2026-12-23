# Rescue packs

A rescue pack is everything Afterlife needs to stand in for the company of one kind
of gadget. It is a text file in YAML that people can read. It never contains code: it
says what the gadget says, what to answer, and how to ask it for something.

Afterlife writes packs by itself. You need this page if you want to read one, correct
one, or write one by hand.

```sh
afterlife inspect some-pack.yaml              # explains a pack in plain words
afterlife prove some-pack.yaml my.alrec       # tests it against a recording
```

A small one, complete except for its notes:

```yaml
afterlife: 1
gadget:
  name: Example Plug
  kind: plug
servers:
  main:
    host: api.example.com
    port: 443
    tls: true
    speaks: http
says:
  - name: state
    to: main
    type: request
    head: POST /v1/state
    reports:
      - control: power
        at: body.relay
        values: { "on": "1", "off": "0" }
    answer:
      status: 200 OK
      headers: ["Content-Type: application/json"]
      text: '{"ok":true,"time":{{time}},"relay":{{relay}}}'
      holes:
        time: { clock: s }
        relay:
          control: power
          values: { "on": "1", "off": "0" }
```

This gadget asks its company every now and then, says whether it is on, and is told
what it should be. It needs no separate command: the answer always says it.

Bigger ones are in [`packs/`](../packs). Those are for the made-up gadgets of the demo.

## The parts

### `gadget`

| Field | Meaning |
| --- | --- |
| `name` | What it is called in the shop. Required, at most 100 letters. |
| `brand`, `model` | The same, in two parts. |
| `kind` | `plug` or `bulb` |
| `notes` | Anything others should know. |
| `single` | `true` if the pack only works for the one gadget it was learned from. |
| `pretend` | `true` if this gadget does not exist. |

### `servers`

Every server the gadget talks to, under a name of your choice (1 to 20 of them).

| Field | Meaning |
| --- | --- |
| `host` | The name the gadget looks up, or an address. |
| `port` | |
| `tls` | `true` if the connection is encrypted. |
| `speaks` | `http`, `websocket`, `mqtt`, or `raw` for a language of its own |
| `split` | For `raw`: how to tell where a message ends. See [below](#raw-connections). |

### `says`

What the gadget says, and what happens then (1 to 200 of them). The first one that fits
counts.

| Field | Meaning |
| --- | --- |
| `name` | Your name for it, unique in the pack. |
| `to` | The server. |
| `type` | `request` (HTTP), `connect`, `subscribe`, `publish` (MQTT), `text`, `binary` (WebSocket), `line`, `frame` (raw) |
| `head` | For HTTP the method and the path, for MQTT the topic. `*` stands for any one part: `lamps/*/up`. |
| `with` | [Fields](#fields) that must have a certain value: `body.cmd: hello` |
| `has` | Fields that must be there, whatever their value is. |
| `reports` | What the message says about the gadget. See [controls](#controls). |
| `answer` | A [message](#messages). Without it, the company says nothing. |
| `then` | More messages, right after the answer. |
| `hold` | Keep the gadget waiting this long if there is no news, such as `25s`. At most `10m`. |
| `delivers` | `true` if commands travel as the answer to this message. |
| `seen` | How often it was in the recording. |

### `commands`

How the company changes something on the gadget (at most 100).

| Field | Meaning |
| --- | --- |
| `sets` | One or more [controls](#controls): `[power]` |
| `to` | The server whose connection carries it. |
| `message` | A [message](#messages). |
| `seen` | How often it was in the recording. |

### `beats`

What the company says again and again by itself (at most 20): `to`, `every` (between `1s`
and `24h`), `message` and `seen`.

### `proof`

How well the pack did in the hidden test. Afterlife fills it in.

| Field | Meaning |
| --- | --- |
| `date`, `minutes`, `actions` | When the test was, how long the recording is, and how often the owner did something in it. |
| `hidden` | The share of the recording that was kept back. |
| `right`, `of` | It foresaw this many messages of the hidden part, out of so many. |
| `drill` | The day on which a real gadget last passed the shutdown drill. |
| `guesses` | How many holes are guesses. |
| `recorder` | The program that made the recording. |

Anybody can write anything in here, so it is a hint, not a promise. The drill with your
own gadget is what counts.

## Fields

Whatever the protocol, Afterlife sees a message as a list of named fields:

| Name | What it is |
| --- | --- |
| `body.state.power` | A value in JSON, a form or `key=value` text. Numbers count list entries: `body.dps.0` |
| `topic.1` | The second part of an MQTT topic. |
| `path.2` | A part of a web address. |
| `query.id` | `?id=…` in a web address. |
| `header.user-agent` | A header of HTTP. |
| `b4-7` | Bytes 4, 5 and 6 of a binary message. Counting begins at 0, and the last number is not included. |
| `kind` | The bytes that `split` calls the kind of a message. |

JSON inside of JSON text, which gadgets love, works like any other JSON:
`body.payload.on`.

`afterlife inspect` shows the fields of a recording.

## Messages

| Field | Meaning |
| --- | --- |
| `status` | HTTP: `200 OK` |
| `headers` | HTTP: a list, in the order the company used. `Content-Length` is corrected by itself. |
| `topic`, `qos`, `retain` | MQTT. `qos` is 0 or 1. |
| `bytes` | Binary content in hex. |
| `text` | Text, exactly as the company wrote it. If there are both, it comes after the bytes. |
| `holes` | What goes into the `{{holes}}`. |

Text is kept exactly as it was, down to every space, because some gadgets are picky.
Only what changes is a hole. Every hole has exactly one source:

| Source | What goes in |
| --- | --- |
| `copy: body.id` | A field of the message that is being answered. |
| `recall: body.token`, `from: hello` | A field of the last message with that name. |
| `control: power` | What the owner wants. See [controls](#controls). |
| `clock: s` | The time: `s` or `ms` since 1970, `http` for a date in a header, or an example of the layout, such as `2006-01-02 15:04:05`. `zone: 3600` is one hour ahead of UTC. |
| `count: connection` | One more each time, beginning with `start` on every connection. With `always`, it never starts again. |
| `invent: {letters: …, length: 32}` | Something made up. With `keep: token`, all holes with that word get the same one. `letters: uuid` makes up a UUID. |
| `address: true` | The address at which Afterlife can be reached. |
| `unknown: "7f"` | Nobody knows what it means. This is what the recording had. |

In `bytes`, `size: 4` says how many bytes a number takes, and `little: true` that the
least significant one comes first.

`guess: true` marks a hole that Afterlife was not sure about.

## Controls

Inside Afterlife, all gadgets are alike. In a pack, a *codec* says how the company
writes it.

| Control | Inside Afterlife | In the pack |
| --- | --- | --- |
| `power` | `on`, `off` | `values: {"on": "1", "off": "0"}` |
| `brightness` | 0 to 100 | `scale: [10, 1000]`: the number at 0% and the one at 100% |
| `temperature` | 0 (warmest) to 100 (coldest) | `scale: [500, 153]`; it may well run backward |
| `color` | `#rrggbb` | `color: rrggbb`, `RRGGBB`, `#rrggbb`, `#RRGGBB`, `number`, `r,g,b` or `hhhhssssvvvv` |

A color can also be spread over several fields. Each of them gets `color: red`,
`green`, `blue`, `hue`, `saturation` or `value`, with a `scale`.

YAML takes a bare `on` or `off` for true and false in some programs. Write them in
quotes.

## Raw connections

Where a connection is nothing but bytes, `split` says where messages end.

```yaml
split: { by: line, end: "\r\n" }   # a line for every message
split: { by: json }                # one JSON object after the other
split: { by: piece }               # whatever arrives at once
split:
  by: frame                        # binary messages with a fixed layout
  frame:
    start: 55aa                    # every message begins with these bytes
    end: aa55                      # … or ends with these
    length: { at: 7, size: 1, add: 10 }   # byte 7, plus 10, is the length of it all
    kind: { at: 3, size: 1 }       # byte 3 tells the kinds of messages apart
    check:                         # the last 2 bytes are a checksum of the rest
      method: crc16-modbus
      before: 2
      from: 0
      until: 2
```

`length` can be `little` as well. Messages that all have the same length use
`size: 16` instead. The checksums:
`crc32`, `crc32c`, `crc16-modbus`, `crc16-ccitt`, `crc16-xmodem`, `crc16-kermit`,
`crc16-arc`, `crc16-x25`, `crc8`, `crc8-maxim`, `adler32`, `sum32`, `sum16`, `sum8`,
`negative-sum8`, `inverted-sum8`, `xor8`. Afterlife fills them in by itself.

## Packs from other people

A pack is data, so the worst it can do is to give a gadget wrong answers. That is not
nothing: an answer can name another server or a file with new software, and some
gadgets will go there. Before Afterlife uses a pack, it looks for addresses that do not
belong to the company and asks you about them. [SECURITY.md](../SECURITY.md) says what
this check finds and what it can't.

Before you give a pack to others, `afterlife inspect` shows you what is in it.
Afterlife replaces everything that it recognizes as yours, such as the gadget's own
number, passwords and tokens. Still, have a look.

## Versions

The first line, `afterlife: 1`, is the version of this format. Older versions of
Afterlife refuse packs with a higher number, and all versions refuse fields they don't
know, so nothing is ever ignored in silence.
