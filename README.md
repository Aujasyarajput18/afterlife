<h1 align="center">Afterlife</h1>

<p align="center"><b>Your smart plugs and bulbs keep working after their company is gone.</b></p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/images/takeover-dark.png">
    <img src="docs/images/takeover.png" width="860" alt="The demo of Afterlife. On the left, a pretend house whose lamp company has just been shut down. On the right, the dashboard says that the living room lamp runs on Afterlife, and lets you switch it on, dim it and choose its color.">
  </picture>
</p>

A smart plug does nothing by itself. It waits for orders from its company, and so does the
app on your phone. When the company switches off its servers, a perfectly good plug becomes
trash.

That happens all the time. Belkin announced
[the end of the app and the cloud](https://www.howtogeek.com/smart-home-brands-that-bricked-products/)
for some of its Wemo gadgets, for January 2026. Google
[turned off the servers](https://www.xda-developers.com/smart-home-devices-being-abandoned-faster-reaching-brands-people-trusted/)
for the first two generations of its Nest thermostats. And when the US Federal Trade
Commission looked at the web pages of 184 smart products, 163 of them
[did not say how long the product would be supported](https://www.ftc.gov/system/files/ftc_gov/pdf/smart-device-makers-failure-to-provide-software-updates-may-leave-you-smarting.pdf).

**Afterlife listens to your gadget and its company while the company is still there. It
works out by itself how the two talk. And on the day the company disappears, it takes over.**
The gadget can't tell the difference. Afterlife runs on a computer in your home, such as a
Raspberry Pi, without any account.

> [!IMPORTANT]
> This is a first version. It has been tested with thousands of pretend gadgets, but
> **no real one has been rescued yet**. If you try it with yours,
> [please tell us how it went](https://github.com/Aujasyarajput18/afterlife/issues/new?template=gadget.yml).

## Try it in two minutes

You need no gadget for this, only [Go](https://go.dev/dl/). The demo is a pretend house with
six gadgets and five made-up companies. Teach Afterlife, shut a company down, and see what
happens:

```sh
git clone https://github.com/Aujasyarajput18/afterlife
cd afterlife
go run ./cmd/afterlife demo
```

Nothing in it is scripted. The gadgets really talk to their companies, and Afterlife knows
nothing about them until you give it a lesson.

## How it works

1. **Listen.** You point your router's DNS setting at Afterlife. The gadget now talks to its
   company through Afterlife. Nothing on the gadget is changed.
2. **Learn.** You switch it on and off in the company's app, dim it, and make it red. That
   takes a few minutes. Afterlife compares what it hears with what you did, and works out the
   rest. It doesn't need to know the brand.
3. **Prove it.** Afterlife has to foresee a part of the recording that it was not shown. Then
   there is a rehearsal with your real gadget: the shutdown drill.
4. **Stand by.** The company stays in charge. When it disappears, or only answers with
   nonsense, Afterlife takes over by itself.

[More about how it works](docs/how-it-works.md)

## What is special about it

- **It learns by watching.** There are great projects that set one brand free, such as
  [Valetudo](https://github.com/Hypfer/Valetudo) for vacuum robots. For each of them, somebody
  had to find out how the gadget works. Afterlife does that part itself.
- **It checks itself before you depend on it.** You see every message it got right or wrong,
  and anything it couldn't explain is marked as unknown.
- **It notices companies that are only half dead.** Their servers often still pick up the
  phone long after anybody is home.
- **It protects you from whoever buys the name.** The names of dead companies are for sale,
  and their new owner could switch your lights. After two weeks, the gadget stays with
  Afterlife.
- **What it learns can be shared.** A [rescue pack](docs/packs.md) is a text file that people
  can read. It contains no code, your personal data is left out, and Afterlife warns you about
  suspicious ones. One person can save a lamp for everybody who has the same one.
- **It helps when your internet is down, too.**

## What it can and cannot rescue

| | |
| --- | --- |
| ✅ | Plugs and bulbs that are controlled through the internet: on and off, brightness, color, warm and cold white |
| ✅ | HTTP, WebSocket and MQTT, lines of text, and binary messages, with and without TLS |
| ❌ | Gadgets that check who they are talking to. That is good security, but it keeps Afterlife out as well. Of 32 devices that researchers tested, [11 could be intercepted](https://moniotrlab.khoury.northeastern.edu/publications/iotls). |
| ❌ | Gadgets that encrypt every message once more, with a key of their own |
| ❔ | Gadgets whose company signs every message. Most of them won't obey anybody else. The shutdown drill will tell. |
| ❌ | Gadgets that never ask for a name, because their company's address is built in, or that don't use TCP |
| ❌ | **Gadgets whose company is already gone.** There is nothing left to listen to, unless somebody has shared a rescue pack for the same kind. |
| 🚫 | Locks, cameras, alarms, and anything that could hurt somebody. [That is on purpose.](docs/safety.md) |

If your gadget can't be rescued, Afterlife tells you so, instead of promising something.

Does your gadget already work without the internet, for example with
[Home Assistant](https://www.home-assistant.io)? Then you don't need Afterlife for it.

## How well does it work?

Nobody can test this with every gadget in the world. So a generator makes up companies that
have never existed, each with its own way of talking, and a made-up owner who gives the
lesson. Then the company dies in one of eight ways.

| The owner … | It worked with |
| --- | --- |
| does what the lesson asks for | **10,000 of 10,000** companies |
| is clumsy: misses values, forgets steps, presses the wrong button | **9,997 of 10,000** companies |

"It worked" means that the gadget did everything its owner wanted after the company was
gone, also after a power cut, and in the home of somebody else who only got the pack. Or
that a rescue was impossible, as with 816 of these companies, and Afterlife said so.

If the servers can't be reached any more, Afterlife takes over within half a minute. If
they still answer, but only with nonsense, it usually takes one to three minutes, and
almost seven in the slowest case.

The generator and the learner were written by the same people, so real gadgets will bring
surprises. [How this was tested](docs/how-it-works.md#how-this-was-tested)

## Use it at home

The [setup guide](docs/setup.md) takes you through it, step by step. It begins with a command
that changes nothing, and tells you whether your computer and your network are ready:

```sh
go build ./cmd/afterlife
./afterlife check
```

Do it **while the company is still there**.

| | |
| --- | --- |
| [Setup guide](docs/setup.md) | From the router to the shutdown drill |
| [Staying safe, and staying legal](docs/safety.md) | What not to plug in, and what to check before you share |
| [How it works](docs/how-it-works.md) | The ideas, and the tests |
| [Rescue packs](docs/packs.md) | How to read and write one |
| [Using it from other programs](docs/api.md) | HTTP and JSON |
| [Security](SECURITY.md) | What is protected, and what is not |

## Helping

The best help is a report about a real gadget, whether it could be rescued or not.
[Everything else is here.](CONTRIBUTING.md)

Afterlife is free software under the [Apache License 2.0](LICENSE), built with
[a few parts by others](THIRD_PARTY_NOTICES.txt). It needs no company, so nobody can switch
it off.
