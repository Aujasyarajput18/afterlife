// The page of one gadget: what it is doing, the lesson, the shutdown drill,
// and everything Afterlife knows about it.
import { h } from "./dom.js";
import { icon } from "./art.js";
import { ask, call, toast } from "./net.js";
import { button, cable, controls, tag } from "./parts.js";
import { cap, clock, controlName, did, drilling, firm, hopeless, situation, teaching, valueName, wish } from "./words.js";

const tabs = [["", "Control"], ["conversation", "Conversation"], ["learned", "What it learned"], ["proof", "Proof"], ["share", "Share"], ["details", "Details"]];

// What this page remembers between two looks at the gadget.
const memory = {};
const mine = (g) => (memory[g.id] ??= { lines: [], last: 0, kept: {}, quiet: false });

const post = (g, what, body) => ask("POST", `gadgets/${g.id}/${what}`, body);

export function gadgetPage(g, tab, ctx) {
  const m = mine(g);
  const busy = teaching(g) || drilling(g);
  return h("main", { key: g.id },
    h("a", { class: "crumb", href: "#/" }, icon("back"), "All gadgets"),
    h("div", { class: "lead" },
      h("div", { class: "row" }, h("h1", {}, g.name), tag(situation(g))),
      cable(g, true),
      !busy && summary(g, ctx)),
    teaching(g) ? lesson(g, ctx) : drilling(g) ? drill(g, m, ctx) : null,
    busy
      ? [h("h2", { class: "live-title" }, "What is being said right now"), conversation(g, m, ctx, 14)]
      : [h("nav", { class: "tabs", "aria-label": "About this gadget" }, tabs.map(([id, name]) => h("a", { href: `#/gadget/${g.id}${id && "/" + id}`, "aria-current": id === tab ? "page" : null }, name))),
        h("div", { key: tab }, ({ conversation: () => conversation(g, m, ctx), learned: () => learned(g, m, ctx), proof: () => proof(g, m, ctx), share: () => share(g, m, ctx), details: () => details(g, m, ctx) }[tab] ?? (() => control(g, ctx)))())]);
}

// The one thing that should happen next.
function summary(g, ctx) {
  const s = situation(g);
  const failed = g.lesson?.state === "failed" && g.lesson.problem;
  const teach = (label, cls = "main") => button(label, () => post(g, "lesson", { do: "start" }), cls);
  const actions = [];
  if (g.pack && g.charge === "company" && g.strange) actions.push(button("Let Afterlife take over", () => post(g, "mode", { mode: "local" }), "main"));
  else if (g.pack && g.charge === "nobody") actions.push(button("Let Afterlife take over", () => post(g, "mode", { mode: "standby" }), "main"));
  else if (g.pack && !g.tested?.passed && g.hunt === null) actions.push(button(g.tested ? "Repeat the shutdown drill" : "Start the shutdown drill", () => post(g, "drill", { do: "start" }), "main"));
  else if (g.pack && g.tested?.passed && g.mode !== "standby" && g.mode !== "local") actions.push(button("Let Afterlife stand by", () => post(g, "mode", { mode: "standby" }), "main"));
  if (!g.pack && g.match) actions.push(button("Use what Afterlife knows", () => post(g, "borrow", { pack: g.match.pack }), "main"));
  if (!g.pack && g.charge === "company" && !hopeless(g)) {
    if (g.silent && !g.heard && !g.match) actions.push(button("Look for its door", () => post(g, "hunt"), "main", { disabled: g.hunt !== null }));
    else actions.push(teach(g.verdict ? "Repeat the lesson" : "Start the lesson", g.match ? "" : "main"));
  }
  return h("div", { class: "stack" },
    h("p", { class: "situation" }, ctx.demo && g.verdict === "nothing" && s.text === g.why[0]
      ? "As far as Afterlife could hear, nothing was changed in the app during the lesson. Use the phone of the pretend house while it lasts, or let the demo do it for you." : s.text),
    failed && h("p", { class: "notice bad" }, failed),
    g.pack && !g.tested && g.from === "lesson" && g.proof?.of ? h("p", {}, `In the hidden test, Afterlife foresaw ${g.proof.right} of ${g.proof.of} messages that it had not been shown. `, h("a", { href: `#/gadget/${g.id}/proof` }, "Look at the test")) : null,
    g.why.slice(s.text === g.why[0] ? 1 : 0).map((w) => h("p", { class: "muted" }, w)),
    actions.length > 0 && h("div", { class: "row" }, actions));
}

const modes = [
  ["standby", "Stand by", (f) => `${f} stays in charge. When it disappears or no longer answers properly, Afterlife takes over by itself.`, true],
  ["local", "Only Afterlife", (f) => `The gadget never talks to ${f} again, even while that still works.`, true],
  ["watch", "Only the company", (f) => `Afterlife passes everything on and never answers by itself.`, false],
  ["off", "Leave it alone", (f) => `The gadget connects to ${f} directly, as if Afterlife were not there.`, false],
];

function control(g, ctx) {
  const name = firm(g);
  return h("div", { class: "two" },
    h("section", { class: "stack" },
      h("h2", {}, "Use it"),
      !g.pack ? h("p", { class: "muted" }, hopeless(g) ? `Only ${name} can control it.` : `Only ${name} can control it so far. After a lesson, you can do it from here.`)
        : g.charge === "afterlife" ? h("div", { class: "card" }, controls(g, ctx.used))
        : [h("p", {}, `${cap(name)} is in charge, so please use its app. These controls work here as soon as Afterlife takes over.`),
          h("dl", { class: "facts" }, g.can.map((c) => [h("dt", {}, controlName[c]), h("dd", {}, valueName(c, g.is[c]))]))]),
    h("section", { class: "stack" },
      h("h2", {}, "Who is in charge"),
      modes.map(([id, title, text, needs]) => h("label", { class: "choice", key: id },
        h("input", { type: "radio", name: "mode", checked: g.mode === id, disabled: needs && !g.pack, on: { change: async () => { if (!(await post(g, "mode", { mode: id }))) ctx.render(); } } }),
        h("b", {}, title), h("span", {}, text(name))))));
}

/* The lesson */

function lesson(g, ctx) {
  const l = g.lesson;
  const name = firm(g);
  if (l.state === "learning") {
    return h("section", { class: "lesson", key: "lesson" }, h("div", { class: "ask", "aria-live": "polite" }, h("h1", {}, "Thinking it through…"), h("p", { class: "muted" }, "Afterlife compares everything the gadget and its company said with what you did, and then tests itself on the part it has not looked at.")));
  }
  const s = l.steps[l.at];
  const doing = ctx.demo?.things.find((t) => t.address === g.address)?.tapping;
  const did = (body) => post(g, "lesson", { step: l.at, ...body });
  let title, text, buttons = [];
  if (s.do === "hello") {
    const slow = ctx.now() - new Date(l.since) > 25000;
    title = slow ? "Unplug it, then plug it back in" : "Waiting for it to say hello";
    text = slow ? "It has not connected again by itself. The lesson goes on as soon as it does." : "Afterlife has hung up for a second, to hear the conversation from its very beginning.";
    ctx.tick();
  } else if (s.do === "replug") {
    title = "Unplug it, then plug it back in";
    text = "Starting from cold, it often says more than usual. " + (l.manual ? "Tell Afterlife when it works again." : "The lesson goes on by itself when it is back.");
    if (l.manual && !doing) buttons = [button("It works again", () => did({ do: "did" }), "main")];
  } else if (s.do === "wait") {
    title = "Hands off for a moment";
    text = "Afterlife listens to what the gadget says when nobody touches it.";
    const far = Math.min(1, (ctx.now() - new Date(l.since)) / 1000 / l.wait);
    buttons = [h("div", { class: "bar", vars: { "--far": String(far) } }, h("i", {}))];
    ctx.tick();
  } else {
    title = [`${wish(s.control, s.value)} in the ${cap(name)} app`, s.control === "color" && [" ", h("span", { class: "patch", vars: { "--c": s.value } })]];
    text = l.deaf ? (ctx.demo ? "Afterlife has learned nothing from your steps so far. Did you do them on the phone of the pretend house?" : `Afterlife has learned nothing from your steps so far. Is the phone’s Wi-Fi off? In the same Wi-Fi, many apps talk to the gadget directly, past ${name}.`)
      : l.at < 2 ? "Afterlife learns by watching what this makes them say to each other." + (ctx.demo ? "" : " Switch the phone’s Wi-Fi off first: in the same Wi-Fi, many apps talk to the gadget directly, and nobody else hears it.")
      : s.again ? `It is not clear yet how ${cap(name)} changes the ${controlName[s.control].toLowerCase()}. A few more tries should help.`
      : s.test ? "This is part of the test. Afterlife will not study it, but has to foresee it."
      : `Wait until the gadget has done it, then go on.${s.control === "power" ? "" : " Close is good enough."}`;
    if (!doing) buttons = [button("Done", () => did({ do: "did" }), "main"), s.control !== "power" && other(s, did)];
  }
  return h("section", { class: "lesson", key: "lesson" },
    h("div", { class: "ask", "aria-live": "polite", key: "step" + l.at },
      h("ol", { class: "steps", role: "img", "aria-label": `Step ${l.at + 1} of ${l.steps.length}` }, l.steps.map((x, i) => h("li", { class: x.state === "done" ? "done" : x.state === "skipped" ? "skipped" : i === l.at ? "now" : "" }))),
      h("h1", {}, title), h("p", { class: "muted" }, text),
      h("div", { class: "row" }, buttons,
        ctx.demo && (doing ? h("span", { class: "muted row" }, h("i", { class: "spin" }), s.do === "set" ? "The demo is tapping for you. Watch the phone." : "The demo does this for you.") : button("Do it all for me", () => ask("POST", "demo/teach", { thing: g.id }), l.at < 2 ? "main" : "")),
        (s.do === "set" || s.do === "replug") && !doing && button("Skip this", () => did({ do: "skip" }), "plain"))),
    h("div", { class: "foot" },
      h("span", {}, "Understood so far:"),
      g.app.map((c) => h("span", { class: `tag ${l.known.includes(c) ? "good" : ""}` }, l.known.includes(c) && icon("check"), controlName[c])),
      h("div", { class: "row end" },
        l.at > l.steps.length / 2 && button("Finish early", () => post(g, "lesson", { do: "finish" }), "plain"),
        button("Stop the lesson", () => post(g, "lesson", { do: "cancel" }), "plain"))));
}

function other(s, did) {
  const color = s.control === "color";
  const input = h("input", { type: color ? "color" : "number", min: 0, max: 100, start: s.value, "aria-label": `What you chose for ${controlName[s.control]}` });
  return h("details", { class: "other", key: "other" }, h("summary", {}, "I chose something else"),
    h("form", { class: "row", on: { submit: (e) => { e.preventDefault(); did({ do: "did", value: e.target.elements[0].value }); } } }, input, !color && "%", h("button", { class: "button" }, "This is what I chose")));
}

/* The shutdown drill */

function drill(g, m, ctx) {
  const d = g.drill;
  const name = firm(g);
  const text = (t) => (t.do === "connect" ? `Accepts Afterlife instead of ${name}` : t.do === "stay" ? "Stays connected when nothing happens" : did(t.control, t.value));
  const mark = (t) => (t.state === "done" ? icon("check") : t.state === "failed" ? icon("cross") : t.state === "doing" ? h("i", { class: "spin" }) : h("i", { class: "wait-dot" }));
  const list = h("ol", { class: "trials" }, d.trials.map((t) => h("li", { class: t.state ?? "" }, mark(t), h("div", {}, text(t), t.why && h("p", { class: "small muted" }, t.why)))));
  const changed = [...new Set(d.trials.filter((t) => t.do === "set" && t.state === "done").map((t) => t.control))];
  if (d.state === "asking") {
    const answer = (worked) => post(g, "drill", { do: "saw", worked });
    return h("section", { class: "lesson", key: "drill" },
      h("div", { class: "ask", "aria-live": "polite" },
        h("h1", {}, "Did it really do all of that?"),
        h("p", {}, "The gadget says so. But only you can see it."), list,
        m.doubt
          ? h("form", { on: { submit: (e) => { e.preventDefault(); m.doubt = false; answer(Object.fromEntries(changed.map((c) => [c, e.target.elements[c].checked]))); } } },
            h("p", {}, "Which of these worked?"),
            h("div", { class: "checks" }, changed.map((c) => h("label", {}, h("input", { type: "checkbox", name: c }), controlName[c]))),
            h("div", { class: "row" }, h("button", { class: "button main" }, "That’s it")))
          : h("div", { class: "row" },
            button("Yes, all of it", () => answer(Object.fromEntries(changed.map((c) => [c, true]))), "main"),
            button("Not everything", () => { m.doubt = true; ctx.render(); }))));
  }
  return h("section", { class: "lesson", key: "drill" },
    h("div", { class: "ask", "aria-live": "polite" },
      h("h1", {}, `As if ${name} were gone`),
      h("p", { class: "muted" }, `Afterlife has cut the line to ${name} and answers in its place. Watch the gadget: does it do what this list says?`), list),
    h("div", { class: "foot" }, h("span", { class: "grow muted" }, `Nothing is lost: ${name} gets it back afterwards.`), button("Stop the drill", () => post(g, "drill", { do: "stop" }), "plain")));
}

/* The conversation */

async function catchUp(g, m, ctx) {
  if (m.busy || g.lines <= m.last) {
    if (g.lines < m.last && !m.busy) (m.lines = []), (m.last = 0); // Afterlife was restarted
    return;
  }
  m.busy = true;
  try {
    const more = await call("GET", `gadgets/${g.id}/lines?after=${m.last}`);
    m.lines = [...m.lines, ...more].slice(-400);
    m.last = m.lines.at(-1)?.n ?? m.last;
  } catch (e) {
    toast(e.message);
  }
  m.busy = false;
  ctx.render();
}

const happened = {
  open: (l, f) => `connected to ${l.local ? "Afterlife, as " : ""}${l.host}`,
  close: () => "hung up",
  gone: (l, f) => `${cap(f)} cannot be reached any more (${l.host})`,
  hollow: (l, f) => `${cap(f)} still takes calls, but does not answer the way it used to (${l.host})`,
  tried: (l, f) => `${cap(f)} could be reached, but is not really back (${l.host})`,
  back: (l, f) => `${cap(f)} is back`,
  parted: (l, f) => `${cap(f)} has been gone for two weeks, so Afterlife keeps the gadget from now on`,
  refused: (l) => `does not trust anybody but the real ${l.host}`,
  done: (l) => `confirmed: ${controlName[l.name] ?? l.name} is ${valueName(l.name, l.text)}`,
  failed: (l) => `did not confirm: ${controlName[l.name] ?? l.name} should be ${valueName(l.name, l.text)}`,
  hunted: (l) => l.text,
};

function conversation(g, m, ctx, few) {
  catchUp(g, m, ctx);
  const name = firm(g);
  const lines = m.lines.filter((l) => m.quiet || !l.quiet).slice(few ? -few : -200).reverse();
  return h("section", { class: "stack" },
    !few && h("p", { class: "muted" }, `Every message between the gadget and ${name}, or Afterlife in its place. Newest first. None of this leaves your home.`),
    !few && h("label", { class: "check" }, h("input", { type: "checkbox", checked: m.quiet, on: { change: (e) => { m.quiet = e.target.checked; ctx.render(); } } }), "Show messages that only keep the line open"),
    lines.length === 0 ? h("p", { class: "muted" }, "Nothing yet.")
      : h("div", { class: "lines card" }, lines.map((l) => {
        if (l.kind !== "said") {
          return h("div", { class: `line event${l.kind === "done" ? " mine" : ""}`, key: l.n }, h("time", {}, clock(l.at, true)), h("span", { class: "way" }, ""), h("span", { class: "name" }, ["gone", "hollow", "tried", "back", "parted"].includes(l.kind) ? "" : g.name), h("span", {}, happened[l.kind]?.(l, name) ?? l.kind));
        }
        const who = l.up ? g.name : l.local ? "Afterlife" : cap(name);
        return h("div", { class: `line ${l.up ? "up" : l.local ? "mine" : "firm"}`, key: l.n }, h("time", {}, clock(l.at, true)), h("span", { class: "way", "aria-hidden": "true" }, l.up ? "→" : "←"), h("span", { class: "name" }, who, l.up && l.name && h("small", {}, l.name)), h("span", {}, l.text || "(empty)"));
      })));
}

/* What it learned, the proof, sharing */

function fetchOnce(g, m, what, ctx) {
  const version = [g.verdict, g.from, g.proof?.date, g.proof?.right, g.lesson?.state, g.brand, g.model].join();
  const kept = m.kept[what];
  if (kept?.version === version) return kept;
  const now = (m.kept[what] = { version });
  call("GET", `gadgets/${g.id}/${what}`).then((v) => { now.value = v; }, (e) => { now.error = e.message; }).finally(ctx.render);
  return now;
}

const waiting = (k) => h("p", { class: "muted" }, k.error ? cap(k.error) + "." : "One moment…");

const sorts = [["copy", "repeated from the gadget"], ["control", "what you want"], ["clock", "time"], ["count", "counter"], ["made", "made up"], ["address", "this computer"], ["unknown", "nobody knows"]];

function hole(x) {
  return h("span", { class: `hole ${x.sort}`, title: cap(x.explain), tabindex: "0", role: "note", "aria-label": `${x.text}: ${x.explain}` }, x.text);
}

function template(a) {
  const show = (x) => (x.hole ? hole(x) : x.text);
  return h("div", { class: "message" }, a.head && h("div", { class: "muted" }, a.head.map(show)), h("div", {}, a.body.length ? a.body.map(show) : "(an empty answer)"));
}

function learned(g, m, ctx) {
  if (!g.pack) return h("p", { class: "muted" }, "Afterlife has not learned anything about this gadget yet.");
  const k = fetchOnce(g, m, "learned", ctx);
  if (!k.value) return waiting(k);
  const { servers, rules, unknown } = k.value;
  const used = new Set(rules.flatMap((r) => r.answers ?? []).flatMap((a) => [...(a.head ?? []), ...a.body]).filter((x) => x.hole).map((x) => (x.sort === "count" ? "count" : x.sort)));
  const name = firm(g);
  const group = (kind, title, text, head) => {
    const some = rules.filter((r) => r.kind === kind);
    return some.length > 0 && h("section", { class: "stack" }, h("h2", {}, title), h("p", { class: "muted" }, text), some.map((r) => h("article", { class: "rule" },
      h("h3", {}, head(r)),
      r.answers?.length ? r.answers.map(template) : h("p", { class: "muted" }, "Needs no answer."),
      r.answers?.some((a) => [...(a.head ?? []), ...a.body].some((x) => x.hole)) && h("ul", { class: "gaps" }, [...new Map(r.answers.flatMap((a) => [...(a.head ?? []), ...a.body]).filter((x) => x.hole).map((x) => [x.text + x.explain, x])).values()].map((x) => h("li", {}, hole(x), " ", x.explain))),
      h("p", { class: "small muted" }, `Seen ${r.seen} ${r.seen === 1 ? "time" : "times"}`, r.tells ? `. It tells Afterlife the ${r.tells.map((c) => controlName[c].toLowerCase()).join(", ")}.` : "."))));
  };
  return h("div", { class: "stack wide" },
    h("p", {}, `This is all Afterlife needs to replace ${name}. Plain text was copied from the recording; colored parts are filled in fresh each time.`),
    h("div", { class: "row legend" }, sorts.filter(([s]) => used.has(s)).map(([s, text]) => h("span", { class: `hole ${s}` }, text))),
    unknown > 0 && h("p", { class: "notice warn" }, `Nobody can explain ${unknown} of these values. Afterlife repeats them as they were, and says so instead of guessing. The hidden test and the drill show whether that matters.`),
    group("answer", "When the gadget says something", "What Afterlife answers, so that the gadget believes its company is there.", (r) => ["It says ", h("em", {}, r.when), r.like && h("span", { class: "mono muted" }, " " + r.like)]),
    group("command", "When you change something", "What Afterlife sends to make the gadget obey.", (r) => `You change ${r.when.split(", ").map((c) => controlName[c]?.toLowerCase() ?? c).join(", ")}`),
    group("beat", "From time to time", "What Afterlife says without being asked.", (r) => `Every ${r.when}`),
    h("section", { class: "stack" }, h("h2", {}, "Servers it stands in for"), h("table", {}, h("tr", {}, ["Name", "Port", "Language"].map((x) => h("th", {}, x))), servers.map((s) => h("tr", {}, h("td", { class: "mono" }, s.host), h("td", {}, s.port), h("td", {}, `${{ http: "Web requests", mqtt: "MQTT", websocket: "WebSocket", frames: "Its own binary language", lines: "Lines of text" }[s.speaks] ?? s.speaks}${s.tls ? ", encrypted" : ""}`))))));
}

function proof(g, m, ctx) {
  const parts = [];
  if (g.tested) {
    const worked = Object.entries(g.tested.worked ?? {});
    parts.push(h("section", { class: "stack" }, h("h2", {}, "The shutdown drill"),
      h("p", {}, g.tested.passed ? `Passed on ${clock(g.tested.at)}. With its company cut off, the gadget did what you asked, and you saw it.` : `Not passed on ${clock(g.tested.at)}.`),
      worked.length > 0 && h("div", { class: "row" }, worked.map(([c, ok]) => h("span", { class: `tag ${ok ? "good" : "bad"}` }, icon(ok ? "check" : "cross"), controlName[c])))));
  }
  if (!g.pack || g.from !== "lesson") {
    parts.push(h("p", { class: "muted" }, g.pack ? "This pack was learned from another gadget, so there is no hidden test here. The shutdown drill is the proof that counts." : "There is nothing to prove yet."));
    return h("div", { class: "stack wide" }, parts);
  }
  const k = fetchOnce(g, m, "exam", ctx);
  if (!k.value) return h("div", { class: "stack wide" }, parts, waiting(k));
  const x = k.value;
  const pick = x.checks[m.check ?? -1];
  parts.unshift(h("section", { class: "stack" }, h("h2", {}, "The hidden test"),
    h("p", { class: "big-number" }, `${x.right} of ${x.of}`),
    h("p", {}, `Afterlife learned a first version of this pack from the beginning of the lesson only. Then it had to foresee every message of ${firm(g)} in the rest, which it had never looked at. ${x.right === x.of ? "It got all of them right." : `It got ${x.of - x.right} wrong.`}${x.new ? ` ${x.new} more could not be foreseen by anybody, because nothing like ${x.new === 1 ? "it" : "them"} had happened before. The finished pack, which knows the whole lesson, gets ${x.new === 1 ? "it" : "them"} right.` : ""}`),
    h("div", { class: "squares", role: "group", "aria-label": "Messages of the test" }, x.checks.map((c, i) => h("button", { type: "button", class: `square ${c.new ? "new" : c.right ? "" : "wrong"}`, "aria-pressed": String(i === m.check), "aria-label": `${c.name}: ${c.new ? "new" : c.right ? "right" : "wrong"}`, on: { click: () => { m.check = i === m.check ? undefined : i; ctx.render(); } } }, c.new ? "" : icon(c.right ? "check" : "cross")))),
    pick ? h("div", { class: "compare card" }, h("h3", {}, `${cap(pick.name)}, ${pick.at.toFixed(1)} seconds into the lesson`), h("p", { class: "small muted" }, `What ${firm(g)} said`), h("pre", {}, pick.want || "(nothing)"), h("p", { class: "small muted" }, "What Afterlife would have said"), h("pre", {}, pick.got || "(nothing)"),
      h("p", { class: "small" }, pick.why || (pick.right ? "Right. Times and counters may differ, as long as they are what they should be." : "")))
      : h("p", { class: "small muted" }, "Pick a square to compare the two.")));
  return h("div", { class: "stack wide" }, parts);
}

function share(g, m, ctx) {
  const use = async (text, sure = "") => {
    m.odd = null;
    try {
      await call("PUT", `gadgets/${g.id}/pack${sure}`, text, "application/yaml");
      ctx.go(`#/gadget/${g.id}`);
    } catch (e) {
      if (e.said?.links) m.odd = { text, links: e.said.links };
      else toast(e.message);
      ctx.render();
    }
  };
  const file = h("input", { type: "file", accept: ".yaml,.yml", id: "pack-file", class: "file", on: { change: async (e) => { const f = e.target.files[0]; e.target.value = ""; if (f) use(await f.text()); } } });
  const parts = [];
  if (g.pack) {
    const k = fetchOnce(g, m, "share", ctx);
    if (!k.value) return waiting(k);
    const s = k.value;
    parts.push(h("section", { class: "stack" }, h("h2", {}, "Give it to somebody else"),
      s.single ? h("p", { class: "notice warn" }, "This pack holds something that only belongs to your gadget, so it would not work for others, and Afterlife does not offer it for sharing. You can keep a copy for yourself.")
        : h("p", {}, `With this file, everybody who owns a ${s.name} can keep it working, even when ${firm(g)} is long gone and there is nothing left to record.`),
      h("p", {}, "These are all the words in it that were copied from your recording. Have a look: is anything about you among them?"),
      h("ul", { class: "texts" }, s.words.map((w) => h("li", {}, w))),
      h("div", { class: "row" }, h("a", { class: "button main", href: `api/gadgets/${g.id}/pack.yaml`, download: "" }, icon("down"), "Download the rescue pack"))));
  }
  parts.push(h("section", { class: "stack" }, h("h2", {}, "Use somebody else’s pack"), h("p", {}, "A pack is a list of what to say, never a program: it cannot do anything to this computer. Only use packs from people you trust all the same, because they decide what your gadget is told."), m.odd ? h("div", { class: "notice bad stack", role: "alert" },
      h("p", {}, h("b", {}, "Something is odd about this pack."), " It tells your gadget about places on the internet that Afterlife does not stand in for:"),
      h("ul", {}, m.odd.links.map((l) => h("li", {}, h("span", { class: "mono" }, l.text), ` (in ${l.where})`, l.file && ", a file from the company itself"))),
      h("p", {}, "A good pack has no reason to do that. A bad one could give your gadget somebody else’s software. Only go on if you know what these are for."),
      h("div", { class: "row" }, button("Don’t use it", () => { m.odd = null; ctx.render(); }, "main"), button("Use it anyway", () => use(m.odd.text, "?sure=yes"), "danger")))
    : h("div", { class: "row" }, h("label", { class: "button", for: "pack-file" }, "Choose a file"), file)));
  return h("div", { class: "stack wide" }, parts);
}

function details(g, m, ctx) {
  const row = (k, v) => [h("dt", {}, k), h("dd", {}, v)];
  return h("div", { class: "two" },
    h("section", { class: "stack" }, h("h2", {}, "About it"),
      h("form", { on: { submit: async (e) => { e.preventDefault(); const f = e.target.elements; if (await ask("PATCH", `gadgets/${g.id}`, { name: f.name.value, brand: f.brand.value, model: f.model.value, address: f.address.value === f.address._start ? undefined : f.address.value })) toast("Saved"); } } },
        h("label", { class: "field" }, "What you call it", h("input", { name: "name", start: g.name, maxlength: 60, required: true })),
        h("label", { class: "field" }, "Brand", h("input", { name: "brand", start: g.brand, maxlength: 40 })),
        h("label", { class: "field" }, "Model", h("input", { name: "model", start: g.model, maxlength: 40 })),
        h("label", { class: "field" }, "Its address at home", h("input", { name: "address", start: g.address, required: true, inputmode: "decimal" })),
        h("p", { class: "small" }, "Afterlife follows a gadget by itself when its address changes. Only fill in another one if it got lost."),
        h("div", {}, h("button", { class: "button" }, "Save")))),
    h("section", { class: "stack" }, h("h2", {}, "On the network"),
      h("dl", { class: "facts" }, row("Address", g.address), row("Talks to", g.hosts.join(", ") || "nobody yet"), row("Last heard", g.heard ? clock(g.heard, true) : "never"), row("Messages", `${g.ups} from it, ${g.downs} to it`)),
      g.recorded && [h("h2", {}, "The recording of the lesson"), h("p", {}, "It holds every word that was said, including the gadget’s passwords. Keep it as a backup, but do not give it to anybody."), h("div", {}, h("a", { class: "button", href: `api/gadgets/${g.id}/lesson.alrec`, download: "" }, icon("down"), "Download the recording"))],
      h("h2", {}, "Start again, or let it go"),
      h("div", { class: "row" },
        button("Repeat the lesson", () => post(g, "lesson", { do: "start" })),
        m.sure ? [button("Yes, forget everything about it", async () => { if (await ask("DELETE", `gadgets/${g.id}`)) ctx.go("#/"); }, "danger"), button("Keep it", () => { m.sure = false; ctx.render(); }, "plain")]
          : button("Remove this gadget", () => { m.sure = true; ctx.render(); }, "danger"))));
}
