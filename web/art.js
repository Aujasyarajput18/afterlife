// The drawings. Everything here is made for this dashboard.
import { art } from "./dom.js";

// The logo is a plug with a halo.
export const logo = () => art(`viewBox="0 0 40 40"><ellipse cx="20" cy="6" rx="9.5" ry="3.2" fill="none" stroke="var(--halo)" stroke-width="2.4"/>
<path d="M14 13v6M26 13v6" stroke="currentColor" stroke-width="3.4" stroke-linecap="round"/>
<path d="M9 19h22v4.5c0 5.6-4.6 9-11 9s-11-3.4-11-9z" fill="currentColor"/><path d="M20 32v7" stroke="currentColor" stroke-width="3.4" stroke-linecap="round"/>`, "logo");

const icons = {
  plug: `<path d="M9 3v5M15 3v5M6 8h12v4a6 6 0 0 1-12 0zM12 18v4"/>`,
  bulb: `<path d="M9 18h6M10 21.5h4M12 2.5a6.5 6.5 0 0 0-3.9 11.7c.6.5.9 1.2.9 2V18h6v-1.800c0-.8.3-1.500.9-2A6.500 6.500 0 0 0 12 2.500z"/>`,
  firm: `<path d="M4 21V9l6-4v4l6-4v16M4 21h16V11h-4M8 13h.01M8 17h.01M12.500 13h.01M12.500 17h.01"/>`,
  power: `<path d="M12 3v8M6.700 6.700a7.500 7.500 0 1 0 10.600 0"/>`,
  check: `<path d="M5 12.500 10 17.500 19.500 7"/>`,
  cross: `<path d="M6 6l12 12M18 6 6 18"/>`,
  down: `<path d="M12 4v12M7 11.500l5 5 5-5M5 20.500h14"/>`,
  back: `<path d="M14.500 5 8 12l6.500 7"/>`,
  play: `<path d="M7 4.500v15l12-7.500z" fill="currentColor"/>`,
  eye: `<path d="M2.500 12S6 5.500 12 5.500 21.500 12 21.500 12 18 18.500 12 18.500 2.500 12 2.500 12z"/><circle cx="12" cy="12" r="2.800"/>`,
  lock: `<path d="M7 11V8a5 5 0 0 1 10 0v3M5.500 11h13v9.500h-13z"/>`,
};

export const icon = (name) => art(`viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.900" stroke-linecap="round" stroke-linejoin="round">${icons[name]}`, "icon");

const glow = (x, y, r) => `<circle class="glow" cx="${x}" cy="${y}" r="${r}" fill="var(--glow)"/>`;

// What stands in the pretend house. The class names decide what moves.
const looks = {
  lamp: `${glow(80, 96, 58)}<path d="M80 0v36" stroke="#5c7284" stroke-width="3"/>
    <circle class="lit" cx="80" cy="92" r="17" fill="var(--glow)"/>
    <path d="M36 88c2-32 20-52 44-52s42 20 44 52z" fill="#2f4658"/><path d="M36 88h88" stroke="#5c7284" stroke-width="4" stroke-linecap="round"/>`,
  hall: `${glow(80, 82, 56)}<rect x="72" y="104" width="16" height="42" rx="5" fill="#2f4658"/><path d="M80 146v-30" stroke="#5c7284" stroke-width="3"/>
    <circle cx="80" cy="82" r="31" fill="#2f4658"/><circle class="lit" cx="80" cy="82" r="31" fill="var(--glow)"/><path d="M58 106h44" stroke="#5c7284" stroke-width="5" stroke-linecap="round"/>`,
  bedside: `${glow(80, 92, 58)}<path d="M80 92v56" stroke="#8aa0b1" stroke-width="6"/><path d="M50 152h60" stroke="#8aa0b1" stroke-width="8" stroke-linecap="round"/>
    <path d="M56 44h48l18 52H38z" fill="#2f4658"/><path class="lit" d="M56 44h48l18 52H38z" fill="var(--glow)"/>`,
  coffee: `<g class="steam" fill="none" stroke="#c9d8e3" stroke-width="3" stroke-linecap="round"><path d="M66 92c-5-6 5-10 0-17"/><path d="M80 92c-5-6 5-10 0-17"/></g>
    <path d="M36 40h84v20H36z" fill="#3b5468"/><path d="M96 60h24v86H96z" fill="#2f4658"/><path d="M32 146h92v9H32z" fill="#3b5468"/>
    <path d="M50 102h42v26c0 8-6 14-14 14H64c-8 0-14-6-14-14z" fill="#1a2a36" stroke="#8aa0b1" stroke-width="2.500"/><path class="lit" d="M52 116h38v12c0 7-5 12-12 12H64c-7 0-12-5-12-12z" fill="#8a5227"/>
    <path d="M50 108h-6c-5 0-8 3-8 8s3 9 9 9h5" fill="none" stroke="#8aa0b1" stroke-width="3"/><circle class="led" cx="108" cy="74" r="4.500"/>`,
  fan: `<path d="M80 110v36" stroke="#8aa0b1" stroke-width="7"/><path d="M52 152h56" stroke="#8aa0b1" stroke-width="9" stroke-linecap="round"/>
    <circle cx="80" cy="74" r="44" fill="#1a2a36" stroke="#5c7284" stroke-width="4"/>
    <g class="blades" fill="#8fb3cc"><path d="M80 74c-8-14-6-34 6-36 11-1 12 18-6 36z"/><path d="M80 74c16 0 32 12 28 23-5 10-22 2-28-23z"/><path d="M80 74c-8 14-26 21-33 12-6-9 9-20 33-12z"/></g>
    <circle cx="80" cy="74" r="6.500" fill="#dfe9f0"/><circle cx="80" cy="74" r="44" fill="none" stroke="#5c7284" stroke-width="1.500" stroke-dasharray="3 9"/>`,
  aquarium: `<path d="M24 62h112v84H24z" fill="#123247"/><path class="lit" d="M24 72h112v74H24z" fill="#1f6d8f"/>
    <path d="M22 52h116v11H22z" fill="#3b5468"/><path d="M24 62v84h112V62" fill="none" stroke="#8aa0b1" stroke-width="3"/>
    <path d="M36 146c4-22-6-24 0-42M44 146c-4-14 6-18 2-28" fill="none" stroke="#3f8f63" stroke-width="4" stroke-linecap="round"/>
    <g class="fish"><path d="M70 104c10-11 26-9 32 0-6 9-22 11-32 0zM71 104l-12-8v16z" fill="#f08a4b"/><circle cx="94" cy="102" r="1.800" fill="#123247"/></g>
    <g class="bubbles" fill="none" stroke="#bfe3f2" stroke-width="1.800"><circle cx="118" cy="128" r="3"/><circle cx="112" cy="112" r="2"/><circle cx="120" cy="98" r="2.600"/></g>`,
};

export const thing = (id, look) => art(`viewBox="0 0 160 160">${looks[id] ?? looks[look]}`, "thing-art");

// The two torn ends of a cable that leads to a company that is gone.
export const fray = () => art(`viewBox="0 0 60 30" fill="none" stroke-linecap="round" stroke-width="2.200"><g class="fray-near"><path d="M2 13c7 0 9 5 15 7M2 13c8 0 12 1 17 0M2 13c6 1 7 8 11 12"/></g><g class="fray-far"><path d="M58 13c-7 0-9-5-15-7M58 13c-8 0-12-1-17 1M58 13c-6-1-7-8-11-11"/></g>`, "fray");

// The plug that somebody pulled out on purpose.
export const pulled = () => art(`viewBox="0 0 60 30" fill="none" stroke-linecap="round" stroke-width="2.600"><path class="fray-near" d="M2 15h8M10 7v16M10 10h9M10 20h9"/><path class="fray-far" d="M58 15h-9M49 6v18h-9V6z"/>`, "fray");
