// The pretend house of the demo: what the gadgets really do, the phone with
// their companies' apps, and the lever that ends a company.
import { h } from "./dom.js";
import { icon, thing } from "./art.js";
import { ask } from "./net.js";
import { button, palette, slider } from "./parts.js";
import { hopeless, teaching } from "./words.js";

const brands = { Glowbert: "#d6336c", Plonk: "#c65400", Tinwatt: "#0b7a55", Lumpkin: "#6741d9", Fortwick: "#3d4b5c" };
const goodbye = {
  Glowbert: "Thank you for six bright years! The Glowbert service has ended. Your bulbs can no longer be controlled.",
  Plonk: "Plonk has been acquired and is no longer supported. Please dispose of your Smart Plug responsibly.",
  Tinwatt: "Can’t reach Tinwatt. Check your internet connection and try again.",
  Lumpkin: "We’re sunsetting Lumpkin to focus on our AI journey. Your lamp is now offline.",
  Fortwick: "Fortwick has closed its doors. Secure Plug is no longer available in your region.",
};

export const stage = { pick: "lamp", used: {} };

export const picked = (demo) => demo.things.find((t) => t.id === stage.pick) ?? demo.things[0];
export const gadgetOf = (state, t) => state.gadgets.find((g) => g.address === t.address);
export const alive = (demo, brand) => demo.firms.find((f) => f.name === brand)?.alive ?? true;

function mix(a, b, part) {
  const n = (v, i) => parseInt(v.slice(i, i + 2), 16);
  return "#" + [1, 3, 5].map((i) => Math.round(n(a, i) + (n(b, i) - n(a, i)) * part).toString(16).padStart(2, "0")).join("");
}

function light(s) {
  const glow = s.color ?? (s.temperature === undefined ? "#ffd394" : mix("#ffae52", "#d3e4ff", s.temperature / 100));
  return { "--glow": glow, "--level": String(s.brightness === undefined ? 1 : s.brightness / 100) };
}

const tell = (what, body) => ask("POST", "demo/" + what, body);

function phone(t, on) {
  const set = (control, value) => tell("tap", { thing: t.id, control, value: String(value) });
  const s = t.state;
  const off = on && !t.reached;
  return h("div", { class: `phone${off ? " offline" : ""}`, key: t.id, vars: { "--firm": brands[t.brand] } },
    h("div", { class: "app" }, h("span", {}, t.brand), h("small", {}, t.model)),
    on ? [
      h("button", { type: "button", class: "big", role: "switch", "aria-checked": String(!off && s.power === "on"), "aria-label": `${t.label} in the ${t.brand} app`, on: { click: () => set("power", s.power === "on" ? "off" : "on") } }, icon("power")),
      h("p", { class: "phone-state" }, off ? `${t.label} is offline` : `${t.label} is ${s.power}`),
      t.controls.includes("brightness") && slider("brightness", s.brightness, set),
      t.controls.includes("temperature") && slider("temperature", s.temperature, set),
      t.controls.includes("color") && palette(s.color, set),
    ] : h("div", { class: "dead" }, icon("cross"), h("b", {}, "Goodbye"), h("p", {}, goodbye[t.brand])));
}

export function house(demo, state, go) {
  const t = picked(demo);
  const on = alive(demo, t.brand);
  return h("aside", { class: "stage", "aria-label": "The pretend house" },
    h("div", { class: "stage-top" }, h("h2", {}, "A pretend house"), button("Start over", async () => { if (await tell("reset")) { stage.pick = "lamp"; stage.used = {}; go("#/"); } })),
    h("p", {}, h("span", { class: "more" }, "Six gadgets that really talk to five made-up companies. "), "Nothing here is scripted. Pick one."),
    h("div", { class: "room" }, demo.things.map((x) => h("button", {
      type: "button", class: "thing", key: x.id, "aria-pressed": String(x === t), "data-on": x.state.power === "on" ? "1" : "0", "data-online": x.online ? "1" : "0", vars: light(x.state),
      on: { click: () => { stage.pick = x.id; const g = gadgetOf(state, x); g ? go(`#/gadget/${g.id}`) : go("#/", "new"); } },
    }, thing(x.id, x.look), h("b", {}, x.label), h("small", {}, h("i", {}), x.online ? "connected" : "blinking")))),
    phone(t, on),
    on ? button(`Shut down ${t.brand} for good`, () => tell("power", { thing: t.brand, on: false }), "danger") : button(`Bring ${t.brand} back`, () => tell("power", { thing: t.brand, on: true })),
    h("div", { class: "row lever" }, h("span", {}, "By hand:"),
      button("Press its button", () => tell("press", { thing: t.id }), "plain"),
      button("Unplug it", () => tell("replug", { thing: t.id }), "plain", { title: "Pulls the plug for a moment" })));
}

// tour says what to try next.
export function tour(demo, state, go) {
  const t = picked(demo);
  const g = gadgetOf(state, t);
  const on = alive(demo, t.brand);
  const no = !!g && hopeless(g);
  const steps = [];
  if (t.id === "hall") steps.push(["Introduce it", !!g], ["Give it a pack Afterlife knows", !!g?.pack]);
  else steps.push(["Teach Afterlife", !!g?.pack || no]);
  if (!no) {
    if (t.id !== "hall") steps.push(["Rehearse the shutdown", !!g?.tested?.passed]);
    steps.push([`Shut ${t.brand} down`, !on], ["Use it anyway", !on && !!stage.used[t.id]]);
  }
  const at = steps.findIndex(([, done]) => !done);
  const here = g && location.hash.startsWith(`#/gadget/${g.id}`);
  const link = g && h("a", { href: `#/gadget/${g.id}` }, t.label);
  let hint;
  if (no) hint = "An honest no: this plug checks who it is talking to. Pick one of the others.";
  else if (at < 0) hint = `${t.label} has outlived its company. ` + (t.id === "lamp" ? `The hallway lamp is from ${t.brand} too: pick it to see how a rescue pack is shared.` : "Pick another one: each brand speaks a different language.");
  else {
    const what = steps[at][0];
    if (what.startsWith("Shut ")) hint = `Press the red button under the phone. It switches off ${t.brand}’s servers and takes its names off the internet.`;
    else if (what === "Use it anyway") hint = g?.charge === "afterlife" && g.online ? ["Its app is dead. ", here ? "Use the controls here instead." : ["Use the controls of ", link, " here instead."]] : "Its app is dead. Give Afterlife a moment to notice…";
    else if (what === "Introduce it") hint = "It is listed under “New devices”, because it has already asked Afterlife for names.";
    else if (what.startsWith("Give it")) hint = ["Afterlife has noticed that ", here ? "it" : link, " is the same kind as the lamp in the living room. No lesson needed."];
    else if (g && teaching(g)) hint = "Do what the lesson asks, on the phone of the pretend house. Or let the demo do it for you.";
    else if (what === "Teach Afterlife") hint = here ? "Start the lesson. It takes about a minute and a half." : ["Open ", link, " and start the lesson."];
    else hint = here ? "Start the shutdown drill, and watch the gadget in the house." : ["Open ", link, " and start the shutdown drill."];
  }
  return h("section", { class: "card tour", "aria-label": "Guided tour" },
    h("ol", {}, steps.map(([name, done], i) => h("li", { class: done ? "done" : i === at ? "now" : "", "aria-current": i === at ? "step" : null }, name))),
    h("p", {}, hint));
}
