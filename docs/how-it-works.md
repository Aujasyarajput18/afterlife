# How Afterlife works

A cheap smart plug can't do anything by itself. It opens a connection to its company,
says "I am plug 4711, I am off", and waits to be told what to do. The app on your phone
talks to the same company. When the company switches its servers off, the plug knocks on
a door that nobody opens, forever.

Afterlife learns what the company says behind that door, and says it when nobody else
does.

```mermaid
flowchart LR
  subgraph before [While the company is there]
    direction LR
    G1[Gadget] <--> A1[Afterlife<br>listens and learns] <--> C1[Company]
  end
  subgraph after [When it is gone]
    direction LR
    G2[Gadget] <--> A2[Afterlife<br>answers]
  end
  before --> after
```

1. [Getting in between](#getting-in-between)
2. [Learning](#learning)
3. [The hidden test](#the-hidden-test)
4. [Standing in](#standing-in)
5. [Noticing that the company is gone](#noticing-that-the-company-is-gone)
6. [When it comes back](#when-it-comes-back)
7. [How this was tested](#how-this-was-tested)

## Getting in between

Nothing is changed on the gadget. Before it can connect to `iot.company.example`, it has
to ask a DNS server for the address. Your router tells it which one, and
[you tell your router](setup.md#3-let-your-gadgets-find-it) that it is Afterlife. For a
gadget it looks after, Afterlife answers with its own address. The gadget connects to
Afterlife, and Afterlife connects to the company and passes everything on, in both
directions. For every other device it is an ordinary DNS server.

Some companies tell their gadgets where to connect next, as a number instead of a name.
That would lead the gadget past Afterlife. So while it passes such an answer on,
Afterlife puts its own address there.

**Encrypted connections.** If the gadget uses TLS, Afterlife answers with a certificate
it has made itself. A careful gadget notices that this is not its company, and hangs up.
Then nothing can be done, and Afterlife says so. But many gadgets never look. That is a
security hole, and it is the hole through which they can be saved. Of 32 devices that
researchers tested, [11 could be intercepted](https://moniotrlab.khoury.northeastern.edu/publications/iotls)
like this.

## Learning

During the lesson, you do simple things in the company's app: on, off, 50%, red. Afterlife
writes down every message, and when you did what. Then it looks for reasons. It knows no
brands, and no names of fields. It only compares:

| What it sees | What it concludes |
| --- | --- |
| Always the same | Copy it. |
| The same as in the gadget's question | Repeat it from the question. |
| Something the gadget said earlier | Remember it. |
| Goes up by one | Count. |
| Follows the clock, however it is written | Use the time. |
| Random, and the gadget repeats it later | A session key. Make up a new one that looks like it. |
| Fits a checksum | Calculate it. |
| Changes when you do something | That is the command. |
| Comes every 40 seconds, whatever happens | Say it every 40 seconds. |
| None of these | "Nobody knows." It says so in the pack, and in the dashboard. |

For a command, it works out how the company writes your wish. "50%" can be `50`, `128`,
`500`, `0.5` or two bytes in the middle of a binary message. "Red" can be `#ff0000`,
three numbers, or a hue of 0.

You don't have to be careful. If you stop the slider at 48 instead of 50, press the wrong
button, or say *Done* too late, Afterlife goes by what the company really told the gadget.
If something stays unclear, the lesson asks for a few more steps.

The result is a [rescue pack](packs.md): a text file that describes the conversation. It
is data, never a program.

It works for conversations in HTTP, WebSocket and MQTT, for lines of text, and for binary
messages, with and without TLS.

## The hidden test

It is easy to explain a recording that you have seen. So Afterlife holds back the end of
it, a third or more, and learns from the beginning only. Then it goes through the hidden
part, message by message, and has to say in advance what the company will answer. You see
the result, with every mistake:

> In the hidden test, Afterlife foresaw 22 of 22 messages that it had not been shown.

After that, the final pack is learned from everything. If something came up in the hidden
part for the first time, nobody could foresee it from the beginning. Then the final pack
has to get it right, or it counts as a mistake too.

This test shows that Afterlife has understood the company. It can't show that the gadget
will believe it, because some gadgets check signatures. That is what the
[shutdown drill](setup.md#5-rehearse-the-shutdown) is for.

## Standing in

When Afterlife takes over, it drops the gadget's connection. The gadget does what it
always does then: it looks up the name, connects and says hello. This time the pack
answers.

Afterlife remembers how you want the gadget to be, and tells it whenever it asks. But it
believes the gadget: if somebody has pressed the button on it, then that is what counts.

Once the gadget belongs to Afterlife for good, it can't find anything on the internet by
name any more, except for the public clocks.

## Noticing that the company is gone

Companies seldom vanish from one day to the next. For months, their names can lead to
servers that say "410 Gone", turn everybody away, or show an advertisement. A gadget that
gets such an answer is just as lost. So Afterlife does not only check whether it can
connect. It listens whether the company still says what it used to say.

A conversation counts as failed if the company hangs up early, says something that makes
no sense, or leaves a question open for more than 30 seconds. After three in a row, over at
least a minute, the company counts as gone. This is how long a gadget had to wait for
Afterlife in our tests:

| What is left of the company | Half of the gadgets | 9 of 10 | The slowest one |
| --- | --- | --- | --- |
| Its name leads nowhere | 5 s | 7 s | 21 s |
| Its computers are switched off | 5 s | 8 s | 21 s |
| Its computers don't even refuse a call | 10 s | 15 s | 28 s |
| It answers every question with an error | 1 min 21 s | 2 min 41 s | 2 min 41 s |
| It answers every question with "we are closed" | 1 min 21 s | 2 min 41 s | 2 min 41 s |
| It answers every question with an advertisement | 1 min 21 s | 2 min 41 s | 2 min 41 s |
| It takes calls, but says nothing | 1 min 49 s | 3 min 37 s | 6 min 35 s |
| The front door works, but nobody is behind it | 1 min 33 s | 3 min 9 s | 6 min 35 s |

Two things can fool it. If Afterlife has never seen that the pack fits, strange answers
could just as well mean that the pack is wrong. Then it does nothing and tells you. And
some companies never say anything unless you press a button in the app. Of those, nobody
can tell from their silence whether they are still alive. If your gadget doesn't react
any more, put Afterlife in charge yourself: open the gadget and choose *Only Afterlife*.

An outage of your internet connection is the same thing for the gadget, so Afterlife
steps in there too.

## When it comes back

Every minute, Afterlife looks whether the company can be reached again. A server that did
take calls but said nothing sensible gets its next chance after five minutes, then after
ten, and so on up to a day. During such a chance the gadget talks to the company, and
Afterlife listens. If all is well, the company keeps the gadget. Otherwise Afterlife takes
it back.

Two things are never done automatically:

- **After two weeks, the gadget stays with Afterlife** until you decide otherwise. The
  names of dead companies are for sale. Whoever buys one could tell every gadget that
  still asks for it what to do.
- **A name that suddenly leads into your own home** is ignored. No company lives there,
  but somebody might want to use your gadget to reach your other devices.

## How this was tested

There are no real gadgets in this project's tests, and until somebody has rescued one,
you should take everything here as a promise and not as a fact. What there is instead:

**A generator for companies.** It makes up companies that have never existed, each with a
protocol of its own: other formats, other names for everything, other ways to number,
sign, encrypt, count and complain, and with gadgets that behave accordingly. A made-up
owner gives the lesson. Then the company dies in one of eight ways, and it is checked
whether the gadget still does what its owner wants, also after a power cut and when
somebody presses its button.

The learner was developed with companies 0 to 49,999. What counts is how it does with
companies it has never seen. There were three such exams, with 10,000 new companies each.
The first two uncovered mistakes. Those were fixed, so their results no longer count. The
third was held once, after the last change to the program:

| | Careful owner | Clumsy owner | What it uncovered |
| --- | --- | --- | --- |
| First exam | 9,988 of 10,000 | 9,980 of 10,000 | Several mistakes. For example, Afterlife took gadgets for encrypted if their messages began with a certain number. |
| Second exam | 9,998 of 10,000 | 9,998 of 10,000 | If a gadget answered within the same millisecond, Afterlife mixed up who had spoken first. A clumsy owner could keep it from understanding how a gadget says that it is off. And one company was a mistake of the generator: not even its own gadget could have understood it. |
| **Third exam** | **10,000 of 10,000** | **9,997 of 10,000** | Three small things, all with clumsy owners. They are still open, and listed below. |

This is the third exam in detail:

| | Careful owner | Clumsy owner |
| --- | --- | --- |
| Companies | 10,000 | 10,000 |
| Everything went as it should | **10,000** | **9,997** |
| … including those where a rescue was impossible, and Afterlife said so | 816 | 815 |
| … and those where it learned only a part, and said so | 0 | 1 |
| Messages it foresaw in the hidden tests | 144,488 of 144,549 | 180,452 of 181,910 |
| Packs without a mistake in the hidden test | 9,473 of 9,497 | 8,916 of 9,390 |

These are the three that failed. One bulb had a switch, and Afterlife did not notice when
somebody pressed it. For another one, the color temperature was never learned, and
Afterlife did not mention that. And one plug could not be rescued, but instead of saying
so, Afterlife asked for one more lesson.

A clumsy owner is somebody who misses values, forgets steps, does things nobody asked for,
and reports them too late.

**Real networks.** The gadgets and companies also run in containers, each with an address
of its own, against the finished program. The gadgets ask Afterlife for every name, as if a
router had told them to, and all clocks are real. This test takes eight minutes: lessons,
drills, the death of three companies in three ways, a power cut, and one company that
returns.

**Wrecked input.** Millions of damaged messages, packs and recordings, to see whether
anything crashes.

All of it runs with `go test ./...` and `sh test/house/run.sh`.
[CONTRIBUTING](../CONTRIBUTING.md) explains more.
