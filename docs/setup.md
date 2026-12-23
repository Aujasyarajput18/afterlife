# Setting up Afterlife at home

The best day to do this is today, while the company is still there. Afterlife
learns by listening to a gadget and its company. Once the company is gone, there
is nothing left to listen to.

Not sure yet? `go run ./cmd/afterlife demo` shows everything in a pretend house,
without any hardware and without changing anything at home.

- [What you need](#what-you-need)
- [1. Check the computer](#1-check-the-computer)
- [2. Start Afterlife](#2-start-afterlife)
- [3. Let your gadgets find it](#3-let-your-gadgets-find-it)
- [4. Teach it](#4-teach-it)
- [5. Rehearse the shutdown](#5-rehearse-the-shutdown)
- [6. Forget about it](#6-forget-about-it)
- [Starting with the computer](#starting-with-the-computer)
- [Using it from your phone](#using-it-from-your-phone)
- [When something does not work](#when-something-does-not-work)
- [Taking it all back](#taking-it-all-back)
- [Where everything is kept](#where-everything-is-kept)

## What you need

- **A gadget** that Afterlife can help: a smart plug or a bulb that works through
  the internet. [What can't be rescued](../README.md#what-it-can-and-cannot-rescue)
  is listed in the README.
- **A computer that stays switched on**, such as a Raspberry Pi, a home server or
  an old laptop. Linux is the best choice, because that is where it was tested. It
  should work on macOS too, but there, only the demo and the tests were tried.
  Windows builds, and nobody has tried it yet.
- **Your router's password**, to change one setting.
- **The company's app on a phone that can work without your Wi-Fi**, for example
  with mobile data. You need that for the lesson only.

There is no finished download yet, so you also need [Go](https://go.dev/dl/) to
build it. The result is one file that needs nothing else:

```sh
git clone https://github.com/Aujasyarajput18/afterlife
cd afterlife
go build ./cmd/afterlife
```

Is the computer that will run it a different one? Then build it for that one, and
copy the file over:

```sh
GOOS=linux GOARCH=arm64 go build ./cmd/afterlife          # Raspberry Pi 3, 4, 5 and Zero 2
GOOS=linux GOARCH=arm GOARM=6 go build ./cmd/afterlife    # older ones, and 32-bit systems
```

## 1. Check the computer

```sh
./afterlife check
```

This changes nothing. It tells you the computer's address, whether other names on
the internet can still be found, and whether the doors that gadgets knock on are
free. Every line that begins with `no` comes with a way to fix it.

On Linux, ordinary users may not open the most important doors. Allow it for this
one program:

```sh
sudo setcap cap_net_bind_service=+ep ./afterlife
```

That permission belongs to the file, so you have to repeat the command after every
update. macOS needs nothing of the kind, but its firewall may ask whether Afterlife
may accept connections. It has to.

## 2. Start Afterlife

```sh
./afterlife run --open
```

The dashboard opens at `http://127.0.0.1:5252`. It is only there for this computer.
[Further down](#using-it-from-your-phone) you can read how to open it to your phone.

Nothing has changed for your gadgets yet.

## 3. Let your gadgets find it

Before a gadget talks to its company, it asks your router where that company is.
From now on, let it ask Afterlife. You change that in the router's settings, not on
the gadget.

1. **Give this computer a fixed address.** Look for "reserve address" or "static
   DHCP". The dashboard shows the computer's address under *Connect more*.
2. **Enter that address as the DNS server.** Routers have two such settings, and it
   is easy to pick the wrong one. You want the one that the router **tells your
   devices**, usually under "DHCP" or "LAN". The other one, under "Internet" or
   "WAN", is for the router itself. Leave the second field empty, or the gadgets
   will sometimes ask around Afterlife.
3. **Unplug the gadget and plug it back in.** About a minute later, the dashboard
   lists it under *New devices*. Choose *This is my gadget* and say what it is.

The gadget still talks to its company, and the company's app still works. Afterlife
only passes everything on.

### Only the gadgets, or the whole home?

Many routers have one DNS setting for all devices. Then your phones and laptops ask
Afterlife as well. It passes their questions on to the DNS server you had before,
and does nothing else with them. But **this computer has to stay on now**: without
it, no device at home finds anything on the internet.

If your router can set the DNS server for single devices, choose only the gadgets.

### With Pi-hole or AdGuard Home

Keep it. Start Afterlife with its address, and send only the gadgets to Afterlife:

```sh
./afterlife run --dns 192.168.1.5
```

The gadgets ask Afterlife, and Afterlife asks Pi-hole about everything it does not
need to know itself. Both want door 53, so they need two computers, or two addresses.

If Pi-hole (or dnsmasq) hands out the addresses in your home, it can also tell just
the gadgets to ask Afterlife:

```
dhcp-host=AA:BB:CC:DD:EE:FF,set:gadgets
dhcp-option=tag:gadgets,option:dns-server,192.168.1.10
```

The first line is for one gadget, so repeat it for each. `192.168.1.10` stands for
the computer that runs Afterlife. In Pi-hole 6, lines like these belong in
*Settings → All settings → Miscellaneous → misc.dnsmasq_lines*. They are ordinary
dnsmasq options, but nobody has tried them together with Afterlife yet.

### The router does not let me change that

Some routers that come with an internet contract don't. There are two ways around
it: a second, cheap router whose Wi-Fi is only for gadgets (Afterlife's computer has
to be in that Wi-Fi too), or a DHCP server of your own, such as the one in Pi-hole.

## 4. Teach it

Open the gadget in the dashboard and choose *Start the lesson*. (If Afterlife
already knows this kind of gadget, because you or somebody else has taught it one
before, it offers *Use what Afterlife knows*. Then you can skip the lesson, but not
the rehearsal.)

**First, switch off the Wi-Fi on your phone.** In the same Wi-Fi, many apps talk to
the gadget directly. The company never hears of that, and Afterlife has nothing to
learn from. With the Wi-Fi off, the app has to go through the company. If your phone
has no mobile data, use any other network that is not your home.

The lesson tells you what to do, one step at a time: switch it on in the app, switch
it off, choose 50%, choose red, unplug it. Do it, see that it worked, and say *Done*.

- If you hit 48% instead of 50%, that is close enough.
- If you did something else, say so with *I chose something else*.
- If something was unclear, Afterlife asks for a few more steps.

At the end, Afterlife tests itself: it learns from the first part of the recording,
and has to foresee every message in the rest. You see the result, including every
mistake.

## 5. Rehearse the shutdown

Now find out whether it would really work. In the **shutdown drill**, Afterlife cuts
the gadget off from its company for a minute or two, takes the company's place, and
switches it on and off. It asks what you saw. Then the company gets its gadget back.

Some gadgets only accept messages that their company has signed. In a recording, that
often looks fine. The drill is what tells you.

A gadget that passes is **protected**. From then on, Afterlife stands by.

## 6. Forget about it

The company stays in charge. When it disappears, or still picks up the phone but no
longer answers properly, Afterlife takes over by itself: usually within seconds, and
within a few minutes for companies that are only half dead. Then you use the gadget
from the dashboard.

If the company comes back within two weeks, it gets its gadget back. After that, only
you can decide that, because the names of dead companies are sometimes bought by
strangers.

An outage of your own internet connection counts too. The gadget works on.

## Starting with the computer

### Linux with systemd

[`deploy/afterlife.service`](../deploy/afterlife.service) gives Afterlife a user of
its own that may do nothing but this:

```sh
sudo install afterlife /usr/local/bin/
sudo install -m 644 deploy/afterlife.service /etc/systemd/system/
sudo systemctl enable --now afterlife
```

To add options such as `--dns`, use `sudo systemctl edit afterlife`:

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/afterlife run --at :5252 --dns 192.168.1.5
```

### Docker, on Linux only

```sh
docker build -t afterlife .
docker run -d --name afterlife --restart unless-stopped --network host \
  --cap-drop ALL --cap-add NET_BIND_SERVICE -v afterlife:/data afterlife
```

Gadgets have to reach Afterlife at the computer's own address. That is why it needs
`--network host`, and why Docker on macOS and Windows is no help here.

## Using it from your phone

By default, only the computer itself can open the dashboard. This opens it to
everybody at home who has the key:

```sh
./afterlife run --at :5252
```

(systemd and Docker, as described above, do that already.) The address and the key
are printed at the start. To see the key later:

| How it was started | Command |
| --- | --- |
| by yourself | `afterlife key` |
| systemd | `sudo afterlife key --data /var/lib/afterlife` |
| Docker | `docker exec afterlife /afterlife key` |

To choose a key of your own, set `AFTERLIFE_KEY` to at least 12 letters.

If the computer also has a name, such as `pi.lan`, add `--names pi.lan`. Afterlife
refuses names that it does not know, because other websites could use one to get at
your gadgets.

**Do not open it to the internet.** The connection is not encrypted. If you want to
switch on the light from far away, use a VPN into your home.

## When something does not work

| What you see | What helps |
| --- | --- |
| `afterlife check` says another program uses port 53 | Often Pi-hole or AdGuard Home. See [above](#with-pi-hole-or-adguard-home). |
| No device ever shows up | Was it the right DNS setting? Is the second field empty? Did you unplug the gadget? Routers that announce a DNS server through IPv6 as well need that changed too. |
| "Can't hear it" | The gadget uses a door that Afterlife does not watch. *Look for its door* in the dashboard usually finds it. If not, and you know the port, start Afterlife with `--ports`. |
| "Nothing learned" | Was the Wi-Fi on the phone off? Repeat the lesson. If it was, the gadget speaks in a way that Afterlife doesn't understand yet. [Tell us about it](https://github.com/Aujasyarajput18/afterlife/issues). |
| "Can't be rescued" | The gadget checks who it is talking to, or encrypts everything with a key that only it and the company have. Good security, bad luck. |
| The drill failed | The company probably signs its messages. The gadget keeps working with its company as before. |
| The company's app says the gadget is offline | Set the gadget to *Leave it alone* and unplug it once. If that helps, please [tell us](https://github.com/Aujasyarajput18/afterlife/issues). |
| Afterlife says that it takes over again and again | The company's server has outages. That is what Afterlife is for. |
| Nothing at home finds anything on the internet | The computer with Afterlife is off, or its address has changed. [Take it back](#taking-it-all-back) in the router, then look into it. |

Some gadgets never ask for names, because the address of their company is built in.
They go around Afterlife, and it can't help them.

## Taking it all back

1. In the router, put the DNS server back to what it was. For most routers that is
   "automatic", or an empty field.
2. Unplug the gadgets and plug them back in. They talk to their companies directly
   again. Afterlife changed nothing on them.
3. Stop Afterlife, and delete the program and its folder.

If a company is already gone, its gadgets stop working again, of course.

## Where everything is kept

| | |
| --- | --- |
| Linux | `~/.config/afterlife` |
| with systemd | `/var/lib/afterlife` |
| macOS | `~/Library/Application Support/afterlife` |
| Windows | `%AppData%\afterlife` |
| Docker | the volume `afterlife` |

`--data` chooses another folder. To move to another computer, copy the folder, and
tell the router the new address.

The recordings in it can contain passwords that a gadget told its company, and the key
opens the dashboard. Only your own user can read them. **Never post the folder
anywhere.** To share what Afterlife has learned, use *Share* in the dashboard: it gives
you the rescue pack, without anything that is yours.
