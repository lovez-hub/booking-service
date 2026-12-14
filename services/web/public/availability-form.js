import { localDateValue, zoneLabel } from "./booking-time.js";
import { button as makeButton } from "./booking-ui.js";
export { element, message as status } from "./booking-ui.js";

export function button(text, onClick) {
  return makeButton(text, "secondary-button", onClick);
}

export function formatMoment(value) {
  const date = new Date(value);
  return new Intl.DateTimeFormat("ru-RU", {
    day: "numeric", month: "long", year: "numeric", hour: "2-digit", minute: "2-digit",
  }).format(date) + " " + zoneLabel(date);
}

export const timeFields = `
  <label class="zone-field">Часовой пояс<select name="zone">
    <option value="local">Местное время</option><option value="utc">UTC</option>
  </select></label>
  <label>Начало<input type="datetime-local" name="start" required></label>`;

export const filterFields = `
  <fieldset class="criteria-fields">
    <legend>Параметры комнаты</legend>
    <label>Минимум мест<input type="number" inputmode="numeric" name="capacity" min="1" step="1" placeholder="Любая вместимость"></label>
    <label>Корпус<input name="building" type="text" placeholder="Любой корпус"></label>
    <label>Оборудование <span class="field-hint">По одному предмету на строку</span>
      <textarea name="equipment" rows="2"></textarea></label>
  </fieldset>`;

function inputTime(date, zone) {
  if (zone === "utc") return date.toISOString().slice(0, 16);
  const hh = String(date.getHours()).padStart(2, "0");
  const mm = String(date.getMinutes()).padStart(2, "0");
  return localDateValue(date) + "T" + hh + ":" + mm;
}

function parseInput(value, zone) {
  return new Date(value + (zone === "utc" ? "Z" : ""));
}

export function initializeCriteria(form, initial = {}) {
  const { start, end, zone, capacity, building, equipment } = form.elements;
  const halfHour = 30 * 60 * 1000;
  const first = initial.start ? new Date(initial.start) : new Date((Math.floor(Date.now() / halfHour) + 1) * halfHour);
  // A repeated local hour can represent two instants. Preserve the selected one.
  if (parseInput(inputTime(first, "local"), "local").getTime() !== first.getTime()) zone.value = "utc";
  start.value = inputTime(first, zone.value);
  if (end) end.value = inputTime(new Date(first.getTime() + 2 * 60 * 60 * 1000), zone.value);
  capacity.value = initial.minCapacity ?? "";
  building.value = initial.building ?? "";
  equipment.value = (initial.equipment || []).join("\n");
  zone.options[0].textContent = "Местное · " + Intl.DateTimeFormat().resolvedOptions().timeZone;
  let previousZone = zone.value;
  zone.addEventListener("change", () => {
    for (const input of [start, end].filter(Boolean)) {
      if (!input.value) continue;
      const date = parseInput(input.value, previousZone);
      if (Number.isFinite(date.getTime())) input.value = inputTime(date, zone.value);
    }
    previousZone = zone.value;
  });
  form.addEventListener("input", () => {
    for (const input of form.querySelectorAll("input,textarea")) input.setCustomValidity("");
  });
}

export function readCriteria(form, includeStart = true) {
  const { start, zone, capacity, building, equipment } = form.elements;
  const criteria = {};
  if (includeStart) {
    const date = parseInput(start.value, zone.value);
    if (!Number.isFinite(date.getTime()) || date.getTime() <= Date.now() || inputTime(date, zone.value) !== start.value) {
      start.setCustomValidity("Выберите существующее время в будущем.");
    } else {
      criteria.start = date.toISOString();
    }
  }
  if (capacity.value) {
    criteria.minCapacity = capacity.valueAsNumber;
    if (!Number.isSafeInteger(criteria.minCapacity)) capacity.setCustomValidity("Введите целое число мест.");
  }
  const encoder = new TextEncoder();
  const validLabel = (label, max) => !/[\u0000-\u001f\u007f]/u.test(label)
    && encoder.encode(label).length <= max && encoder.encode(label.toLowerCase()).length <= max;
  if (building.value.trim()) {
    criteria.building = building.value.trim();
    if (!validLabel(criteria.building, 128)) building.setCustomValidity("Название корпуса должно занимать до 128 байт.");
  }
  const tags = equipment.value.split(/\r?\n/).map(tag => tag.trim()).filter(Boolean);
  if (tags.length) {
    criteria.equipment = tags;
    if (tags.length > 12 || tags.some(tag => !validLabel(tag, 48))) {
      equipment.setCustomValidity("Укажите до 12 предметов, каждый до 48 байт.");
    }
  }
  return form.reportValidity() ? criteria : null;
}

export function readEnd(form, start) {
  const { end, zone } = form.elements;
  const date = parseInput(end.value, zone.value);
  const duration = date.getTime() - Date.parse(start);
  if (!Number.isFinite(duration) || inputTime(date, zone.value) !== end.value || duration <= 0 || duration > 7 * 86400000) {
    end.setCustomValidity("Укажите окончание после начала, в пределах семи суток.");
    end.reportValidity();
    return null;
  }
  return date.toISOString();
}

export function criteriaQuery(criteria) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(criteria)) {
    if (Array.isArray(value)) value.forEach(item => params.append(key, item));
    else params.set(key, String(value));
  }
  return params.toString();
}
