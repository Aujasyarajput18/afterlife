// Pieces that several pages use.
import { h } from "./dom.js";
import { fray, icon, logo, pulled } from "./art.js";
import { ask } from "./net.js";
import { cap, colorName, controlName, firm, same, valueName } from "./words.js";

const pulse = new Map();

// beat notices new messages, so that they can travel along the cable.
function beat(g) {
  let p = pulse.get(g.id);
  if (!p) pulse.set(g.id, (p = { ups: g.ups, downs: g.downs }));
  if (g.ups !== p.ups) (p.ups = g.ups), (p.up = p.up === "0" ? "1" : "0");
  if (g.downs !== p.downs) (p.downs = g.downs), (p.down = p.down === "0" ? "1" : "0");
  return p;
}

const dot = (way, n, late) => n && h("i", { class: `dot ${way}${late ? " late" : ""}`, "data-n": n });

// cable shows who a gadget is connected to.
export function cable(g, big) {
  const p = beat(g);
  const mine = g.charge === "afterlife";
  const away = g.gone ? "cut" : mine ? "off" : g.online ? "" : "loose";
  const name = firm(g);
  const label = `${g.name} is ${g.online ? "connected to" : "not connected to"} Afterlife. ` + (g.gone ? `${name} is gone.` : mine ? `Nothing is passed on to ${name}.` : `Afterlife passes everything on to ${name}.`);
  return h("div", {},
    h("div", { class: `cable${big ? " big" : ""}`, role: "img", "aria-label": label },
      h("div", { class: `node item${g.online ? " on" : ""}` }, icon(g.kind === "bulb" ? "bulb" : "plug")),
      h("div", { class: `seg home${g.online ? "" : " loose"}` }, dot("up", p.up), dot("down", p.down, !mine)),
      h("div", { class: `node me${mine ? " boss" : ""}` }, logo()),
      h("div", { class: `seg away ${away}` }, !away && dot("up", p.up), !away && dot("down", p.down), away === "cut" && fray(), away === "off" && pulled()),
      h("div", { class: `node firm${g.gone ? " gone" : mine ? "" : " boss"}` }, icon("firm"))),
    big && h("div", { class: "cable-names", "aria-hidden": "true" }, h("span", {}, g.name), h("span", {}, "Afterlife"), h("span", {}, cap(name))));
}

export const swatches = ["#ff0000", "#ff8000", "#ffd000", "#00c853", "#0060ff", "#8000ff", "#ff3d9a", "#ffffff"];

const held = (e) => { e.target._held = true; };

export function slider(control, value, set) {
  const v = value ?? 50;
  return h("label", { class: `slide ${control}`, key: control },
    h("span", {}, controlName[control]),
    h("span", { class: "muted" }, control === "brightness" ? `${v}%` : valueName(control, v)),
    h("input", { type: "range", min: 1, max: 100, value: v, on: { input: held, change: (e) => { e.target._held = false; set(control, e.target.value); } } }));
}

export function palette(value, set) {
  return h("div", { class: "swatches", role: "group", "aria-label": "Color", key: "color" },
    swatches.map((c) => h("button", { type: "button", class: "swatch", vars: { "--c": c }, "aria-label": colorName(c), title: colorName(c), "aria-pressed": String(same("color", value, c)), on: { click: () => set("color", c) } })),
    h("input", { type: "color", "aria-label": "Another color", value: value ?? "#ffffff", on: { input: held, change: (e) => { e.target._held = false; set("color", e.target.value); } } }));
}

// controls let the owner use a gadget that runs on Afterlife.
export function controls(g, done) {
  const set = async (control, value) => {
    if (await ask("POST", `gadgets/${g.id}/set`, { control, value: String(value) })) done?.(control);
  };
  return h("div", { class: "controls" }, g.can.map((c) => {
    const busy = g.want[c] !== undefined && !same(c, g.want[c], g.is[c]) && !g.result[c];
    const now = busy ? g.want[c] : g.is[c];
    const note = busy ? h("span", { class: "waiting" }, "on its way…") : g.result[c] === "failed" && h("span", { class: "waiting" }, "the gadget did not answer");
    if (c === "power") {
      return h("div", { class: "switch", key: c },
        h("button", { type: "button", class: "toggle", role: "switch", "aria-checked": String(now === "on"), "aria-label": g.name, on: { click: () => set("power", now === "on" ? "off" : "on") } }),
        h("b", {}, now === undefined ? "Not known yet" : valueName("power", now)), note);
    }
    return h("div", { key: c }, c === "color" ? palette(now, set) : slider(c, now, set), note);
  }));
}

export function tag({ tag, tone }) {
  return h("span", { class: `tag ${tone}` }, tone === "good" && icon("check"), tone === "bad" && icon("cross"), tag);
}

export const button = (label, click, cls = "", more = {}) => h("button", { type: "button", class: `button ${cls}`, on: { click }, ...more }, label);
