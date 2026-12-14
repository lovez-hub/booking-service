import { localDay } from "./booking-time.js";

export function element(tag, className, text) {
  const node = document.createElement(tag);
  if (className) node.className = className;
  if (text !== undefined) node.textContent = text;
  return node;
}

export function button(text, className, action) {
  const node = element("button", className, text);
  node.type = "button";
  node.addEventListener("click", action);
  return node;
}

export function message(text, isError = false) {
  const node = element("p", isError ? "workspace-error" : "workspace-status", text);
  node.setAttribute("role", isError ? "alert" : "status");
  return node;
}

export function retry(container, text, action) {
  container.replaceChildren(message(text, true), button("Повторить", "secondary-button", action));
}

export function requestKey() {
  return crypto.getRandomValues(new Uint32Array(4)).join("-");
}

export function conferenceURL(value) {
  if (!value) return null;
  try {
    const url = new URL(value);
    if (url.username || url.password || !["https:", "http:"].includes(url.protocol)) return null;
    return url.href;
  } catch {
    return null;
  }
}

export async function availableSlots(request, roomId, value) {
  const { start, end, dates } = localDay(value);
  const responses = await Promise.all(dates.map(date =>
    request("/rooms/" + encodeURIComponent(roomId) + "/slots/list?date=" + date)));
  const daySlots = responses.flatMap(response => response.slots).filter(slot => {
    const time = Date.parse(slot.start);
    return time >= start.getTime() && time < end.getTime();
  }).sort((a, b) => Date.parse(a.start) - Date.parse(b.start));
  const now = Date.now();
  return { start, end, slots: daySlots.filter(slot => Date.parse(slot.start) > now),
    startedSlots: daySlots.filter(slot => Date.parse(slot.start) <= now) };
}
