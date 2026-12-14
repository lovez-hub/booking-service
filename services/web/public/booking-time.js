const clock = new Intl.DateTimeFormat("ru-RU", { hour: "2-digit", minute: "2-digit" });
const calendarDate = new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "long", year: "numeric" });
const zone = new Intl.DateTimeFormat("ru-RU", { timeZoneName: "shortOffset" });

export function localDateValue(date) {
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `${date.getFullYear()}-${month}-${day}`;
}

// The API partitions slots by UTC date. A local calendar day can span two partitions.
export function localDay(value) {
  const start = new Date(value + "T00:00:00");
  const end = new Date(start);
  end.setDate(end.getDate() + 1);
  const first = start.toISOString().slice(0, 10);
  const last = new Date(end.getTime() - 1).toISOString().slice(0, 10);
  return { start, end, dates: first === last ? [first] : [first, last] };
}

export function zoneLabel(value) {
  return zone.formatToParts(new Date(value)).find(part => part.type === "timeZoneName").value;
}

export function timeRange(start, end, includeZone = false) {
  const from = new Date(start);
  const to = new Date(end);
  const changedOffset = from.getTimezoneOffset() !== to.getTimezoneOffset();
  const format = date => clock.format(date) + (changedOffset ? " " + zoneLabel(date) : "");
  const nextDay = localDateValue(from) !== localDateValue(to);
  const suffix = includeZone && !changedOffset ? " " + zoneLabel(from) : "";
  return format(from) + "–" + format(to) + suffix + (nextDay ? " (+1 день)" : "");
}

export function meetingTime(start, end) {
  return calendarDate.format(new Date(start)) + ", " + timeRange(start, end, true);
}
