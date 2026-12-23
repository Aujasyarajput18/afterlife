// Talking to Afterlife on this computer. Nothing here leaves the home.

export async function call(method, path, body, kind = "application/json") {
  const o = { method, headers: {} };
  if (method !== "GET") {
    o.headers["Content-Type"] = kind;
    o.body = body === undefined ? "{}" : kind === "application/json" ? JSON.stringify(body) : body;
  }
  let r;
  try {
    r = await fetch("api/" + path, o);
  } catch {
    throw new Error("Afterlife does not answer. Is it still running?");
  }
  const said = await r.json().catch(() => ({}));
  if (!r.ok) {
    const e = new Error(said.error ?? `Something went wrong (${r.status}).`);
    e.status = r.status;
    e.said = said;
    throw e;
  }
  return said;
}

let hiding;
export function toast(text) {
  const box = document.getElementById("toast");
  box.replaceChildren();
  if (!text) return;
  const p = document.createElement("div");
  p.className = "toast";
  p.textContent = text.charAt(0).toUpperCase() + text.slice(1) + (/[.!?…]$/.test(text) ? "" : ".");
  box.append(p);
  clearTimeout(hiding);
  hiding = setTimeout(() => box.replaceChildren(), 7000);
}

// ask does something and tells the owner if it did not work.
export async function ask(method, path, body, kind) {
  try {
    const r = await call(method, path, body, kind);
    toast("");
    return r;
  } catch (e) {
    toast(e.message);
    return null;
  }
}

// follow keeps the page up to date.
export function follow(onState, onTrouble) {
  const source = new EventSource("api/events");
  source.onmessage = (e) => onState(JSON.parse(e.data));
  source.onerror = async () => {
    try {
      await call("GET", "state");
    } catch (e) {
      onTrouble(e);
    }
    if (source.readyState === EventSource.CLOSED) setTimeout(() => follow(onState, onTrouble), 2000);
  };
  return source;
}
