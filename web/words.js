// Everything the dashboard says about a gadget.

const colors = { "#ff0000": "red", "#00ff00": "green", "#0000ff": "blue", "#0060ff": "blue", "#ffffff": "white", "#ff8000": "orange", "#ffd000": "yellow", "#00c853": "green", "#8000ff": "purple", "#ff3d9a": "pink", "#ff80ff": "light pink" };
export const colorName = (v) => colors[v] ?? v;

export const controlName = { power: "Power", brightness: "Brightness", temperature: "White tone", color: "Color" };

const tones = { 0: "as warm as it goes", 25: "a quarter of the way from warm to cold", 50: "halfway between warm and cold", 75: "three quarters of the way from warm to cold", 100: "as cold as it goes" };

// wish is an instruction for the owner.
export function wish(control, value) {
  switch (control) {
    case "power": return value === "on" ? "Turn it on" : "Turn it off";
    case "brightness": return value === "100" ? "Set it to full brightness" : `Set the brightness to ${value}%`;
    case "temperature": return `Make the white ${tones[value] ?? value + "% cold"}`;
    case "color": return `Make it ${colorName(value)}`;
  }
  return `Set ${control} to ${value}`;
}

// did is the same, when it is Afterlife that does it.
export function did(control, value) {
  switch (control) {
    case "power": return value === "on" ? "Turns on" : "Turns off";
    case "brightness": return `Goes to ${value}% brightness`;
    case "temperature": return Number(value) < 50 ? "Turns to a warm white" : "Turns to a cold white";
    case "color": return `Turns ${colorName(value)}`;
  }
  return `${control} becomes ${value}`;
}

export function valueName(control, value) {
  if (value === undefined) return "not known yet";
  switch (control) {
    case "power": return value === "on" ? "On" : "Off";
    case "color": return colorName(value);
    case "temperature": return Number(value) < 34 ? "warm" : Number(value) > 66 ? "cold" : "neutral";
  }
  return `${value}%`;
}

export function same(control, a, b) {
  if (a === undefined || b === undefined) return a === b;
  if (control === "brightness" || control === "temperature") return Math.abs(a - b) <= 1;
  if (control === "color") {
    const part = (v, i) => parseInt(v.slice(i, i + 2), 16);
    return [1, 3, 5].every((i) => Math.abs(part(a, i) - part(b, i)) <= 4);
  }
  return a === b;
}

// domain guesses a company's own name on the internet.
export function domain(host) {
  const parts = host.split(".");
  const last = parts.length > 2 && parts.at(-2).length <= 3 && parts.at(-1).length === 2 ? 3 : 2;
  return parts.slice(-last).join(".");
}

export function firm(g) {
  if (g.brand) return g.brand;
  return g.hosts.length ? domain(g.hosts[0]) : "its company";
}

export const cap = (s) => s.charAt(0).toUpperCase() + s.slice(1);

export function clock(iso, seconds) {
  const d = new Date(iso);
  const o = { hour: "2-digit", minute: "2-digit" };
  if (seconds) o.second = "2-digit";
  const time = d.toLocaleTimeString([], o);
  return d.toDateString() === new Date().toDateString() || seconds ? time : `${d.toLocaleDateString([], { day: "numeric", month: "long" })}, ${time}`;
}

// hopeless gadgets check who they are talking to. Nobody can help them.
export const hopeless = (g) => g.verdict === "no" || (!!g.refused && !g.heard && !g.pack);

export const teaching = (g) => g.lesson?.state === "running" || g.lesson?.state === "learning";
export const drilling = (g) => g.drill?.state === "running" || g.drill?.state === "asking";
export const safe = (g) => g.pack && !g.lost && ((g.tested?.passed && g.mode === "standby") || (g.charge === "afterlife" && g.online)) && !teaching(g) && !drilling(g);

// situation sums up how a gadget is doing.
export function situation(g) {
  const name = firm(g);
  const Name = cap(name);
  if (teaching(g)) {
    return g.lesson.state === "learning"
      ? { tag: "Lesson", tone: "blue", text: "Working out what all of that meant…" }
      : { tag: "Lesson", tone: "blue", text: `The lesson is at step ${g.lesson.at + 1} of ${g.lesson.steps.length}.` };
  }
  if (g.drill?.state === "running") return { tag: "Shutdown drill", tone: "blue", text: `For the gadget, ${name} is gone. Afterlife is trying to replace it.` };
  if (g.drill?.state === "asking") return { tag: "Shutdown drill", tone: "blue", text: "The drill is waiting for your answer: did it really work?" };
  if (g.hunt !== null) return { tag: "Searching", tone: "blue", text: `Looking for the door it knocks on: ${Math.round(g.hunt * 100)}%.` };
  if (g.lost) return { tag: "Moved", tone: "bad", text: `Another device has its old address, ${g.address}, now. As soon as it asks for ${name} again, Afterlife will recognize it. Unplug it and plug it back in.` };
  if (hopeless(g)) return { tag: "Can’t be rescued", tone: "bad", text: g.why[0] ?? `It checks that it is really talking to ${g.refused} and hangs up on anyone else. That is good security, but it means nobody can stand in for ${name}.` };
  if (g.charge === "afterlife") {
    if (g.trying) return { tag: "Checking", tone: "blue", text: `${Name} can be reached again. For a minute or two, the gadget may talk to it, to find out whether it still looks after its gadgets. If not, Afterlife takes over again.` };
    if (!g.online) return { tag: "Waiting for it", tone: "", text: "Afterlife is ready, but the gadget has to connect first. That can take a minute or two. If it takes longer, unplug it and plug it back in." };
    if (g.parted) return { tag: "Runs on Afterlife", tone: "good", text: `${Name} disappeared on ${clock(g.gone)}. The names of dead companies are sometimes sold to strangers, so after two weeks Afterlife stopped looking whether anybody answers there. If ${name} really is back, choose “Stand by” to let it try again.` };
    return g.gone
      ? { tag: "Runs on Afterlife", tone: "good", text: `${Name} has not looked after it since ${clock(g.gone)}. Afterlife took over, and the gadget has not noticed.` }
      : { tag: "Runs on Afterlife", tone: "good", text: `Afterlife answers it. ${Name} hears nothing from it any more.` };
  }
  if (g.charge === "nobody") {
    return g.pack
      ? { tag: "Company gone", tone: "bad", text: `${Name} has not looked after it since ${clock(g.gone)}. Afterlife knows this gadget and can take over.` }
      : { tag: "Company gone", tone: "bad", text: `${Name} has not looked after it since ${clock(g.gone)}, and Afterlife never got to know this gadget. If somebody else has made a rescue pack for it, you can use that.` };
  }
  if (g.strange) return { tag: "Odd answers", tone: "bad", text: `${Name} answers, but not the way this rescue pack expects. If its app still works, the pack is for another kind of gadget. If the app has stopped working, let Afterlife take over.` };
  if (g.pack && g.mode === "standby" && g.heard && !g.online) return { tag: "Line dropped", tone: "blue", text: `It has just lost ${name}. If it can’t get back there, Afterlife takes over.` };
  if (g.pack) {
    if (g.tested?.passed && g.mode === "standby") return { tag: "Protected", tone: "good", text: `If ${name} disappears one day, Afterlife takes over by itself.` };
    if (g.tested?.passed) return { tag: "Not standing by", tone: "", text: `Afterlife could replace ${name}, but you told it not to do so by itself.` };
    if (g.verdict === "partly") return { tag: "Partly protected", tone: "", text: g.why[0] ?? "Afterlife can only do some of what the app can." };
    if (g.tested) return { tag: "Drill failed", tone: "bad", text: g.why[0] ?? "In the last shutdown drill, the gadget did not get along with Afterlife." };
    if (g.mode === "standby") return { tag: "Standing by, not tested", tone: "blue", text: `If ${name} disappears, Afterlife takes over by itself. Whether this gadget accepts that, only a shutdown drill can show.` };
    return { tag: "Learned, not tested yet", tone: "", text: `Afterlife knows how ${name} talks. A shutdown drill shows whether the gadget is happy without it.` };
  }
  if (g.match) return { tag: "Known kind", tone: "blue", text: g.match.from ? `This is the same kind of gadget as “${g.match.from}”. What Afterlife learned there works here too.` : `Afterlife already has a rescue pack for this kind: ${g.match.name}.` };
  if (g.silent && !g.heard) return { tag: "Can’t hear it", tone: "bad", text: "It asks this computer for names, but then connects to a door that Afterlife does not watch yet." };
  if (!g.heard) return { tag: "Waiting for it", tone: "", text: "Afterlife has not heard from it yet. Unplug it and plug it back in." };
  if (g.verdict === "nothing" && g.why.length) return { tag: "Nothing learned", tone: "bad", text: g.why[0] };
  if (g.verdict === "unsure" && g.why.length) return { tag: "Not understood", tone: "bad", text: g.why[0] };
  return { tag: "Not protected", tone: "", text: `It works for as long as ${name} does. Teach Afterlife how it talks, before that changes.` };
}
