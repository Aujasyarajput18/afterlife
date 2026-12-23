# Helping

Thank you! The most useful thing you can do needs no programming: **try Afterlife with a
real gadget, and tell us what happened.** So far, it has only met pretend ones.

- [Tell us about your gadget](https://github.com/Aujasyarajput18/afterlife/issues/new?template=gadget.yml),
  also if it could not be rescued. That is worth just as much.
- [Report a bug](https://github.com/Aujasyarajput18/afterlife/issues/new?template=bug.yml)
- Security problems: [please not in public](SECURITY.md#reporting-a-problem).

## Sharing a rescue pack

If your gadget has passed the shutdown drill, others can use what Afterlife learned.

1. In the dashboard, open *Share*, and read every word on the list. Is anything on it yours?
2. Download the pack, and save it as `packs/brand-model.yaml`.
3. Test it: `go test ./packs`
4. Open a pull request. Say which gadget it is, where and when you bought it, and what
   you tried in the drill.

Packs that only work for one single gadget (`single: true`) can't be accepted. Neither can
packs for locks, cameras, alarms, or [anything else that is dangerous](docs/safety.md).
Never attach a recording: it can contain passwords.

## Working on the code

You need [Go](https://go.dev/dl/), and nothing else. There is nothing to install and
nothing to configure.

```sh
go run ./cmd/afterlife demo      # try everything in a pretend house
go test ./...                    # about a minute
```

To work on the dashboard, let the demo read its pages from the folder, and reload:

```sh
go run ./cmd/afterlife demo --pages web
```

| Folder | What is in it |
| --- | --- |
| `cmd/afterlife` | The commands. |
| `internal/wire` | Takes messages apart: HTTP, MQTT, WebSocket, JSON, binary. |
| `internal/record` | Recordings. |
| `internal/learn` | Works out a pack from a recording, and tests it. |
| `internal/pack` | Rescue packs. |
| `internal/engine` | Stands in for a company, following a pack. |
| `internal/relay` | Stands between the gadgets and their companies. |
| `internal/home` | The household: gadgets, lessons, drills, and what is saved. |
| `internal/api`, `web` | The dashboard. |
| `internal/pretend`, `internal/vnet` | Pretend companies, gadgets and networks. |
| `internal/trial` | Plays the whole life of a pretend gadget. |
| `internal/demo` | The pretend house. |

[How Afterlife works](docs/how-it-works.md) explains the ideas behind it.

### The big test

Most mistakes in the learner only show up with protocols nobody has thought of. So there
is a generator that makes up companies, each from a number:

```sh
go test ./internal/trial -run TestCompanies -v -companies 2000            # careful owners
go test ./internal/trial -run TestCompanies -v -companies 2000 -clumsy    # clumsy ones
go test ./internal/trial -run TestOne -v -seed 12                         # look closely at one
```

`-from 5000` begins with another company, and `-show 5` prints fewer mistakes.

**Companies 0 to 999,999 are for development.** Improve the learner with those as much as
you like. If you fix one that failed, add it to `TestOnceFailed`, so that it stays fixed.

Those from 1,000,000 on are for exams. If you look at the mistakes of an exam and then
change the learner, its result means nothing any more. In that case, hold a new exam with
companies nobody has seen, and say so. Used up so far: 1,000,000 to 1,009,999, 2,000,000 to
2,009,999, and 3,000,000 to 3,009,999. Our
[published results](docs/how-it-works.md#how-this-was-tested) come from the third exam.

### More tests

```sh
go test -race ./...                                                   # a few minutes
go test ./internal/learn -run xxx -fuzz '^FuzzLearn$' -fuzztime 1m    # wrecked input
sh test/house/run.sh                                                  # real networks, with Docker
```

The last one takes nine minutes, because everything in it happens in real time.

If wrecked input breaks something, Go saves it in a folder called `testdata/fuzz`. Keep that
file when you have fixed the mistake: from then on, it is a test.

### What a change should look like

- **No code in packs.** A pack is data that everybody can read.
- **Nothing leaves the home.** No telemetry, no accounts, no search for updates, and
  nothing in the dashboard that is loaded from elsewhere.
- **Say what you don't know.** If the learner can't explain something, it says so. A wrong
  promise is worse than none.
- **Plugs and bulbs** for now. Other harmless gadgets are welcome, but please talk to us
  first.
- New behavior comes with a test. If a pretend company could have shown the problem, teach
  the generator to make such companies.
- New dependencies need a very good reason.
- Write short, plain sentences, in the dashboard and in comments. People who have never
  heard of MQTT should be able to follow.

By sending a change, you agree that it is published under the
[Apache License 2.0](LICENSE), like the rest. Be kind: the
[code of conduct](CODE_OF_CONDUCT.md) fits on one screen.
