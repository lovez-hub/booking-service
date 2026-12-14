import { button, element as createElement, message } from "./booking-ui.js";

export function element(tag, text, className) {
  return createElement(tag, className, text);
}

export function action(label, callback, className = "secondary-button") {
  return button(label, className, callback);
}

export { message as status };

export function failure(target, text, retry, error) {
  const forbidden = error?.status === 403;
  target.replaceChildren(message(forbidden ? "Доступ к разделу есть только у администратора." : text, true));
  if (!forbidden) target.append(action("Повторить", retry));
}

export function fieldList(entries) {
  const list = element("dl", undefined, "op-fields");
  for (const [label, value] of entries) {
    if (value == null || value === "") continue;
    const term = element("dt", label);
    const body = element("dd");
    body.append(value);
    list.append(term, body);
  }
  return list;
}

const dateTime = new Intl.DateTimeFormat("ru-RU", {
  timeZone: "UTC", day: "numeric", month: "short", year: "numeric", hour: "2-digit", minute: "2-digit",
});
export function utcTime(value) {
  return value ? dateTime.format(new Date(value)) + " UTC" : "";
}
