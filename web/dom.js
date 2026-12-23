// A few helpers to describe a page and to change only what is different from
// the page that is there. Enough for this dashboard, and nothing to install.

const SVG = "http://www.w3.org/2000/svg";
const dispatch = (e) => e.currentTarget._on?.[e.type]?.(e);

export function h(tag, props, ...kids) {
  const svg = tag.startsWith("svg:");
  const node = svg ? document.createElementNS(SVG, tag.slice(4)) : document.createElement(tag);
  for (const [name, v] of Object.entries(props ?? {})) {
    if (name === "checked") node.checked = node._checked = !!v;
    if (v === undefined || v === null || v === false || name === "checked") continue;
    if (name === "on") {
      node._on = v;
      for (const type of Object.keys(v)) node.addEventListener(type, dispatch);
    } else if (name === "vars") {
      for (const [k, x] of Object.entries(v)) node.style.setProperty(k, x);
    } else if (name === "key") node._key = v;
    // value and checked follow the page; start is only where a field begins,
    // so that nothing the owner has typed is ever overwritten.
    else if (name === "value") node.value = node._value = String(v);
    else if (name === "start") v === true ? (node.checked = true) : (node.value = node._start = v);
    else node.setAttribute(name, v === true ? "" : v);
  }
  add(node, kids);
  return node;
}

function add(node, kids) {
  for (const kid of kids) {
    if (Array.isArray(kid)) add(node, kid);
    else if (kid !== null && kid !== undefined && kid !== false && kid !== "") node.append(kid.nodeType ? kid : String(kid));
  }
}

// art turns a drawing into nodes.
export function art(markup, cls) {
  const doc = new DOMParser().parseFromString(`<svg xmlns="${SVG}" aria-hidden="true" ${markup}</svg>`, "image/svg+xml");
  const node = document.importNode(doc.documentElement, true);
  if (cls) node.setAttribute("class", cls);
  return node;
}

function same(a, b) {
  return a.nodeType === b.nodeType && a.nodeName === b.nodeName && a._key === b._key;
}

export function patch(old, fresh) {
  if (old.nodeType === 3) {
    if (old.data !== fresh.data) old.data = fresh.data;
    return;
  }
  for (const a of fresh.attributes) if (a.name !== "style" && old.getAttribute(a.name) !== a.value) old.setAttribute(a.name, a.value);
  for (const a of [...old.attributes]) if (a.name !== "style" && a.name !== "open" && !fresh.hasAttribute(a.name)) old.removeAttribute(a.name);
  if (old.style && old.style.cssText !== fresh.style.cssText) old.style.cssText = fresh.style.cssText;
  if (fresh._on) for (const type of Object.keys(fresh._on)) if (!old._on?.[type]) old.addEventListener(type, dispatch);
  old._on = fresh._on;
  if (fresh._value !== undefined && !old._held && document.activeElement !== old && old.value !== fresh._value) old.value = fresh._value;
  if (fresh._checked !== undefined && old.checked !== fresh._checked) old.checked = fresh._checked;
  fill(old, [...fresh.childNodes]);
}

// fill makes the children of a node look like the given ones.
export function fill(node, fresh) {
  const keyed = new Map();
  for (const kid of node.childNodes) if (kid._key !== undefined) keyed.set(kid._key, kid);
  let at = node.firstChild;
  for (const kid of fresh) {
    const twin = kid._key !== undefined ? keyed.get(kid._key) : at;
    if (twin && same(twin, kid)) {
      if (twin !== at) node.insertBefore(twin, at);
      else at = at.nextSibling;
      patch(twin, kid);
    } else {
      node.insertBefore(kid, at);
      if (at && at._key === undefined && kid._key === undefined) {
        const gone = at;
        at = at.nextSibling;
        gone.remove();
      }
    }
  }
  while (at) {
    const gone = at;
    at = at.nextSibling;
    gone.remove();
  }
}
