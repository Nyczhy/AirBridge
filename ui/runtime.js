import { spring } from 'motion';

const icons = LUCIDE_PATHS;
export const icon = (name) =>
  '<svg aria-hidden="true" viewBox="0 0 24 24" width="20" height="20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">' +
  icons[name] +
  '</svg>';

const reduced = matchMedia('(prefers-reduced-motion: reduce)');
const curve = 'cubic-bezier(0.32, 0.72, 0, 1)';
const model = spring({ keyframes: [0, 1], stiffness: 300, damping: 30, mass: 1 });
const values = Array.from({ length: 25 }, (_, i) => model.next(i * 16).value);
values[values.length - 1] = 1;

export function move(el, x, y) {
  if (reduced.matches || !el.animate || (!x && !y)) return;
  el.animate(
    values.map((p) => ({ transform: 'translate(' + x * (1 - p) + 'px,' + y * (1 - p) + 'px)' })),
    { duration: 384 },
  );
}
export function enter(el) {
  if (reduced.matches || !el.animate) return;
  el.animate(
    [
      { transform: 'translateY(8px)', opacity: 0 },
      { transform: 'translateY(0)', opacity: 1 },
    ],
    { duration: 280, easing: curve },
  );
}
// Animate just the changed numerals. The string used for accessibility and
// text selection is always the current value; ::before paints the old digit.
export function number(el, value) {
  if (el.textContent === value) return;
  const old = el.textContent;
  if (!old || reduced.matches || !el.animate) {
    el.textContent = value;
    return;
  }
  const fragment = document.createDocumentFragment();
  Array.from(value).forEach((char, i) => {
    const before = old[old.length - value.length + i];
    if (!/\d/.test(char) || !before || !/\d/.test(before) || char === before) {
      fragment.append(char);
      return;
    }
    const clip = document.createElement('span'),
      digit = document.createElement('span');
    clip.className = 'digit';
    digit.dataset.last = before;
    digit.textContent = char;
    clip.append(digit);
    fragment.append(clip);
    digit.animate([{ transform: 'translateY(100%)' }, { transform: 'translateY(0)' }], {
      duration: 260,
      easing: curve,
    });
  });
  el.replaceChildren(fragment);
}
