# Security

Afterlife sits between your gadgets and the internet, and it can switch things in your
home. This page says what it protects, what it does not, and how to report a problem.

## Reporting a problem

Please don't open a public issue for something that could hurt people who use Afterlife.
Choose **Report a vulnerability** under *Security* on the
[project page](https://github.com/Aujasyarajput18/afterlife/security). Only the people
who maintain Afterlife can read that.

Say what somebody could do, and how. A small example helps more than a long report. There
is no reward, but if you like, you will be named when it is fixed.

Fixes go into the newest version only.

## What could go wrong, and what is done about it

### Somebody else opens your dashboard

- It only listens to the computer it runs on, until you choose otherwise.
- After that, other devices need the key: 100 random bits, unless you set your own.
  Whoever tries a wrong one has to wait for a second.
- Websites that you visit can't use your browser to get at it. Afterlife refuses names
  that it doesn't know, requests from other websites, and forms.
- The page loads nothing from the internet, and the browser is told to forbid it.

**Not protected:** the connection between your phone and the dashboard is not encrypted.
Somebody in your Wi-Fi who can listen in can also read the key. Never open the dashboard
to the internet. Everybody with an account on the computer that runs Afterlife can use the
dashboard without a key.

### A rescue pack from somebody else is harmful

A pack is data. It can't run anything on your computer or read your files. But it decides
what your gadget hears, and that can include "get your new software from this address".

- When you load a pack, Afterlife looks for addresses that don't belong to the company, and
  for files that look like software. If it finds any, it shows them to you and asks first.
- Once a gadget belongs to Afterlife for good, it finds nothing on the internet by name,
  except for the public clocks.
- Sizes, depths and waiting times are limited, so a pack can't keep Afterlife busy forever.

**Not protected:** Afterlife can't recognize an address that is encrypted, or that is
written as plain bytes in a binary message. A number instead of a name also goes around the
DNS. So only use packs from people you trust, or read them first: `afterlife inspect`
explains a pack in plain words.

### Somebody buys the company's name

The names of dead companies are for sale. Their new owner could give orders to every
gadget that still asks for them. That is why a gadget whose company has been gone for two
weeks stays with Afterlife, until you decide otherwise. Names that suddenly lead into your
home are ignored.

**Not protected:** if somebody takes over a name within two weeks and speaks the company's
language perfectly, Afterlife can't tell the difference. Neither could the gadget without
Afterlife.

### Your recordings get into the wrong hands

A recording contains everything the gadget and its company said during a lesson. That can
include passwords, and even the name of your Wi-Fi. Recordings stay in Afterlife's folder,
which only your own user can read. Afterlife never sends them anywhere.

*Share* gives you the rescue pack, not the recording. It leaves out values that belong to
your gadget alone, and shows you every word that is left, so that you can check it.

**Not protected:** there is no guarantee that a pack is free of personal data, because
nobody can recognize that in every language in the world. Read the list before you publish
a pack.

### Afterlife makes a gadget less safe

Afterlife can only help gadgets that don't check who they are talking to. Those were never
safe: anybody in between could always do what Afterlife does. While Afterlife passes a
conversation on, it doesn't check the company's certificate either, because many companies
use one that only their own app knows. This is no worse than before, but no better.

A gadget without a company gets no more updates. Consider giving such gadgets a Wi-Fi of
their own, together with Afterlife's computer.

### Afterlife itself has a bug

It reads messages from gadgets, companies and strangers, so it has to survive anything. It
is written in Go, which rules out most memory errors, and it was fed with millions of
damaged messages. It needs no administrator rights: on Linux, it only needs permission to
open the low ports. The [systemd unit](deploy/afterlife.service) gives it a user of its
own, which can only write into Afterlife's folder and can't look into anybody else's.

It is built from two libraries, one by the makers of Go and one by the YAML project. It has
no telemetry, and never looks for updates by itself.
