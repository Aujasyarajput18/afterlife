// The dashboard. It draws what Afterlife on this computer reports, every time
// something changes.
import { fill, h } from "./dom.js";
import { icon, logo } from "./art.js";
import { ask, call, follow, toast } from "./net.js";
import { button, cable, controls, tag } from "./parts.js";
import { cap, clock, controlName, domain, firm, safe, situation } from "./words.js";
import { gadgetPage } from "./gadget.js";
import { gadgetOf, house, picked, stage, tour } from "./stage.js";

const app = document.getElementById("app");
let state = null;
let trouble = "";
let locked = false;
let skew = 0;
let drawing = false;
let ticking = 0;

function go(to, section) {
  if (location.hash === to) render();
  else location.hash = to;
  if (section) setTimeout(() => document.getElementById(section)?.scrollIntoView({ behavior: "smooth" }), 150);
}

function render() {
  if (drawing) return;
  drawing = true;
  requestAnimationFrame(() => {
    drawing = false;
    draw();
  });
}

const ctx = {
  render, go,
  now: () => Date.now() - skew,
  tick() { // something on the page moves with the clock
    clearTimeout(ticking);
    ticking = setTimeout(render, 250);
  },
  used() { if (state.demo) stage.used[picked(state.demo).id] = true; render(); },
  get demo() { return state?.demo; },
};

function draw() {
  if (locked) return fill(app, [login()]);
  if (!state) return fill(app, [h("p", { class: "page" }, trouble || "One moment…")]);
  const [, where, id, tab = ""] = location.hash.split("/");
  const g = where === "gadget" && state.gadgets.find((x) => x.id === id);
  if (g && state.demo) stage.pick = state.demo.things.find((t) => t.address === g.address)?.id ?? stage.pick;
  document.title = g ? `${g.name} · Afterlife` : "Afterlife";
  document.body.classList.toggle("demo", !!state.demo);
  const page = g ? gadgetPage(g, tab, ctx) : where === "connect" ? connect() : overview();
  fill(app, [h("div", { class: "shell" },
    state.demo && house(state.demo, state, go),
    h("div", { class: "page" },
      h("header", { class: "top" },
        h("a", { class: "brand", href: "#/" }, logo(), "Afterlife"),
        h("nav", { "aria-label": "Pages" }, h("a", { href: "#/", "aria-current": where !== "connect" ? "page" : null }, "Gadgets"), h("a", { href: "#/connect", "aria-current": where === "connect" ? "page" : null }, "Connect more"))),
      trouble && h("p", { class: "notice bad" }, trouble),
      state.demo && tour(state.demo, state, go),
      page))]);
}

/* What is wrong with the network */

function warnings() {
  return [
    state.was && h("div", { class: "notice bad stack", key: "was" },
      h("p", {}, h("b", {}, `This computer’s address has changed from ${state.was} to ${state.address}.`), " Your router still sends the gadgets to the old one, so Afterlife can’t hear them."),
      h("p", {}, "Give this computer a fixed address, and enter it as the DNS server. ", h("a", { href: "#/connect" }, "How to do that"))),
    state.detour && h("div", { class: "notice bad stack", key: "detour" },
      h("p", {}, h("b", {}, "Your router asks this computer itself, in place of your gadgets."), " So Afterlife can’t tell them apart."),
      h("p", {}, "The router’s settings know two kinds of DNS server: the one it asks itself, usually under “Internet”, and the one it tells your devices, usually under “DHCP” or “LAN”. Change only the second one.")),
  ];
}

/* All gadgets */

function overview() {
  const known = state.gadgets;
  return h("main", { key: "overview", class: "stack wide" },
    warnings(),
    known.length === 0 && h("section", { class: "stack" },
      h("h1", {}, "Your gadgets should outlive their company"),
      h("p", { class: "situation" }, "Afterlife sits between a smart gadget and its company, learns what they say to each other, and takes over when the company shuts its servers down."),
      h("div", { class: "picture" }, cable({ id: "nobody", name: "Your gadget", brand: "Its company", kind: "bulb", hosts: [], charge: "company", online: true, gone: null, ups: 0, downs: 0 }, true)),
      h("ol", { class: "how" },
        h("li", {}, h("h3", {}, "Connect it"), h("p", {}, "One setting in your router sends the gadget’s questions to this computer.")),
        h("li", {}, h("h3", {}, "Teach Afterlife"), h("p", {}, "For a few minutes, you use the gadget with its own app while Afterlife listens.")),
        h("li", {}, h("h3", {}, "Rehearse the end"), h("p", {}, "Afterlife cuts the line to the company and answers in its place. You see whether everything still works.")),
        h("li", {}, h("h3", {}, "Forget about it"), h("p", {}, "The company stays in charge. On the day it disappears, Afterlife takes over by itself."))),
      h("p", {}, state.asked ? "Devices are already asking this computer for names. Pick one below to get started." : "First, your gadgets have to find this computer."),
      !state.asked && h("div", {}, h("a", { class: "button main", href: "#/connect" }, "Connect the first one"))),
    known.length > 0 && h("section", { class: "stack" }, h("h1", {}, "Your gadgets"), h("div", { class: "grid" }, known.map(card))),
    state.strangers.length > 0 && strangers());
}

function card(g) {
  const s = situation(g);
  const mine = g.charge === "afterlife" && g.pack && g.online && g.drill?.state !== "running" && g.drill?.state !== "asking";
  return h("article", { class: `card stack${safe(g) ? " safe" : ""}`, key: g.id },
    h("div", { class: "row between" }, h("h2", {}, h("a", { href: `#/gadget/${g.id}` }, g.name)), tag(s)),
    cable(g),
    mine ? controls({ ...g, can: g.can.filter((c) => c === "power" || c === "brightness") }, ctx.used) : h("p", { class: "said" }, s.text),
    mine && g.gone && h("p", { class: "small muted" }, `Without ${cap(firm(g))} since ${clock(g.gone)}.`));
}

function strangers() {
  return h("section", { class: "stack", id: "new" },
    h("h2", {}, "New devices"),
    h("p", { class: "muted" }, "These asked this computer for names. Is one of your gadgets among them? The names usually give it away."),
    h("div", { class: "grid" }, state.strangers.map((s) => {
      const names = [...new Set(s.names.map(domain))].reverse();
      return h("article", { class: "card stack", key: s.address },
        h("div", { class: "row between" }, h("h3", {}, s.match ? `Probably a ${s.match.name}` : names[0] ?? s.address), h("span", { class: "tag" }, s.address)),
        s.names.length > 0 && h("p", { class: "small muted" }, "Asked for ", s.names.slice(-4).reverse().join(", "), s.names.length > 4 && ` and ${s.names.length - 4} more`),
        h("details", { key: "form" }, h("summary", { class: "button" }, "This is my gadget"), introduce(s)));
    })));
}

function introduce(s) {
  const send = async (e) => {
    e.preventDefault();
    const f = e.target.elements;
    const body = { name: f.name.value, brand: f.brand.value, model: f.model.value, kind: f.kind.value, address: s ? s.address : f.address.value, controls: ["power", "brightness", "temperature", "color"].filter((c) => f[c].checked) };
    const g = await ask("POST", "gadgets", body);
    if (g) go(`#/gadget/${g.id}`);
  };
  const demo = s && state.demo?.things.find((t) => t.address === s.address);
  const kind = s?.match?.kind ?? (demo?.controls.length > 1 ? "bulb" : "plug");
  return h("form", { class: "introduce", on: { submit: send } },
    !s && h("label", { class: "field" }, "Its address at home", h("input", { name: "address", required: true, placeholder: "192.168.1.23", inputmode: "decimal" })),
    h("label", { class: "field" }, "What do you call it?", h("input", { name: "name", required: true, maxlength: 60, start: demo?.label ?? "" })),
    h("label", { class: "field" }, "Brand", h("input", { name: "brand", maxlength: 40, start: demo?.brand ?? "" })),
    h("label", { class: "field" }, "Model", h("input", { name: "model", maxlength: 40, start: demo?.model ?? "" })),
    h("fieldset", {}, h("legend", {}, "What is it?"), h("div", { class: "checks" }, ["plug", "bulb"].map((k) => h("label", {}, h("input", { type: "radio", name: "kind", value: k, start: k === kind }), cap(k))))),
    h("fieldset", { class: "bulb-only" }, h("legend", {}, "What can you change in its app?"), h("div", { class: "checks" }, ["power", "brightness", "temperature", "color"].map((c) => h("label", {}, h("input", { type: "checkbox", name: c, start: c === "power" || !!demo?.controls.includes(c), disabled: c === "power" }), controlName[c])))),
    h("div", {}, h("button", { class: "button main" }, "Add it")));
}

/* How to connect a gadget */

const uses = { 53: "tells gadgets where their company is", 123: "tells gadgets what time it is", 80: "web", 443: "encrypted web", 1883: "MQTT", 8883: "encrypted MQTT" };

function connect() {
  const broken = state.ports.filter((p) => p.error);
  const dns = broken.find((p) => p.port === 53 && p.packets);
  return h("main", { key: "connect", class: "stack wide" },
    warnings(),
    h("h1", {}, "Let your gadgets find this computer"),
    state.demo && h("p", { class: "notice" }, "This is the demo, so everything is connected already. At home, this is what you would do."),
    h("p", { class: "situation" }, "Before a gadget can talk to its company, it asks your router where that company is. Let it ask this computer instead."),
    h("ol", { class: "how" },
      h("li", {}, h("h3", {}, "Give this computer a fixed address"), h("p", {}, "In the router’s settings, look for “reserve address” or “static DHCP”. This computer is ", h("b", {}, state.address), " now, and should stay that.")),
      h("li", {}, h("h3", {}, "Enter that address as the DNS server"), h("p", {}, "It is the one the router tells your devices, usually under “DHCP” or “LAN”, not the one under “Internet”. Enter ", h("b", {}, state.address), " and leave the second field empty, or the gadgets will sometimes ask around Afterlife."), h("p", {}, "If your router can set this for single devices, choose only the gadgets. Otherwise your whole home asks this computer for names, and it has to stay switched on.")),
      h("li", {}, h("h3", {}, "Unplug the gadget and plug it back in"), h("p", {}, "A minute later it shows up here under “New devices”."))),
    !state.was && !state.detour && h("p", { class: state.asked ? "notice" : "notice warn" }, state.asked ? `It works: a device last asked this computer at ${clock(state.asked, true)}.` : "No device has asked this computer for a name yet."),
    h("p", { class: "muted" }, "What Afterlife does not need to know, it passes on to your usual DNS server. You use Pi-hole or AdGuard Home? Keep it: start Afterlife with ", h("code", {}, "--dns"), " and its address, and send only the gadgets here."),
    h("h2", {}, "Add a gadget by hand"),
    h("details", { key: "by-hand" }, h("summary", { class: "button" }, "I know its address"), introduce(null)),
    h("h2", {}, "Doors that Afterlife watches"),
    broken.length > 0 && h("div", { class: "notice bad stack" },
      h("p", {}, broken.length === state.ports.length ? "Afterlife could not open any door." : `Afterlife could not open ${broken.length === 1 ? "one door" : `${broken.length} doors`}.`, " Gadgets that need them can’t be heard."),
      dns && h("p", {}, "Door 53 is the most important one. On most computers, only administrators may open it, so Afterlife has to be started that way. Sometimes another program such as Pi-hole already uses it."),
      h("p", {}, "This command tells you what to do about it: ", h("code", {}, "afterlife check"))),
    h("table", {}, h("tr", {}, ["Door", "Used for", "State"].map((x) => h("th", {}, x))), state.ports.map((p) => h("tr", { key: `${p.port}${p.packets}` }, h("td", {}, p.port, p.packets && h("span", { class: "muted" }, " UDP")), h("td", {}, uses[p.port] ?? "gadgets with a door of their own"), h("td", {}, p.error ? h("span", { class: "tag bad" }, icon("cross"), p.error) : h("span", { class: "tag good" }, icon("check"), "open"))))));
}

/* The key */

function login() {
  return h("main", { class: "page login" }, h("div", { class: "card stack" }, h("a", { class: "brand" }, logo(), "Afterlife"), h("h1", {}, "What is the key?"), h("p", { class: "muted" }, "This command shows it, on the computer that Afterlife runs on: ", h("code", {}, "afterlife key"), ". It is only needed once on every device."),
    h("form", { on: { submit: async (e) => {
      e.preventDefault();
      if (await ask("POST", "login", { key: e.target.elements.key.value.trim() })) { locked = false; start(); }
    } } }, h("label", { class: "field" }, "Key", h("input", { name: "key", type: "password", autocomplete: "current-password", required: true })), h("div", {}, h("button", { class: "button main" }, "Open")))));
}

function start() {
  follow((s) => {
    state = s;
    skew = Date.now() - new Date(s.now);
    trouble = "";
    render();
  }, (e) => {
    if (e.status === 401) locked = true;
    else trouble = e.message;
    render();
  });
}

const place = () => location.hash.split("/").slice(1, 3).join();
let was = place();
addEventListener("hashchange", () => {
  toast("");
  render();
  if (place() !== was) scrollTo(0, 0); // not when only the tab has changed
  was = place();
});
call("GET", "state").then(start, (e) => {
  if (e.status === 401) locked = true;
  else trouble = e.message;
  render();
  if (e.status !== 401) start();
});
