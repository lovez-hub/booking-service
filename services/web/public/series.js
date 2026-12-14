import { button, element, message, requestKey } from "./booking-ui.js";
import { meetingTime } from "./booking-time.js";

const occurrenceLabels = {
  available: "Свободно", occupied: "Уже занято", closed: "Комната закрыта",
  past: "Время прошло", unscheduled: "Вне расписания", booked: "Забронировано",
};

function occurrenceTime(item) {
  return meetingTime(item.start, new Date(Date.parse(item.start) + 30 * 60_000));
}

function utcDayAt(start, days) {
  const date = new Date(start);
  date.setUTCDate(date.getUTCDate() + days);
  return date.getUTCFullYear() > 9999 ? "9999-12-31" : date.toISOString().slice(0, 10);
}

export function mountSeries(container, { request, roomId, start, isCurrent, setBusy, navigate, notify }) {
  container.innerHTML = `
    <p class="booking-hint">Встреча повторяется каждые семь дней в одно и то же время UTC, до 26 недель.</p>
    <form class="series-range">
      <label>Первая встреча, UTC<input name="first" type="datetime-local" required></label>
      <label>Последняя дата, UTC<input name="until" type="date" required></label>
      <button class="secondary-button" type="submit">Показать даты</button>
    </form>
    <div class="series-preview"></div>`;
  const form = container.querySelector("form");
  const { first, until } = form.elements;
  const previewButton = form.querySelector("button");
  const preview = container.querySelector(".series-preview");
  first.value = new Date(start).toISOString().slice(0, 16);
  first.min = new Date().toISOString().slice(0, 16);
  first.max = "9999-12-31T23:59";
  function updateBounds() {
    if (!first.value) return;
    const iso = new Date(first.value + "Z");
    if (!Number.isFinite(iso.getTime()) || iso.getUTCFullYear() > 9999) return;
    until.min = utcDayAt(iso, 0);
    until.max = utcDayAt(iso, 26 * 7 - 1);
    if (!until.value || until.value < until.min || until.value > until.max) until.value = utcDayAt(iso, 21);
  }
  updateBounds();
  let version = 0;
  form.addEventListener("input", event => {
    version++;
    first.setCustomValidity("");
    if (event.target === first) updateBounds();
    preview.replaceChildren();
    previewButton.disabled = false;
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (previewButton.disabled || !form.reportValidity()) return;
    const revision = ++version;
    const current = () => isCurrent() && version === revision;
    const start = new Date(first.value + "Z");
    if (start.getTime() <= Date.now()) {
      first.setCustomValidity("Выберите время начала в будущем.");
      first.reportValidity();
      return;
    }
    const spec = { roomId, start: start.toISOString(), until: until.value };
    previewButton.disabled = true;
    preview.replaceChildren(message("Проверяем свободные даты…"));
    try {
      const { occurrences } = await request("/booking-series/preview", { method: "POST", body: spec });
      if (!current()) return;
      const group = element("fieldset", "series-dates");
      group.append(element("legend", "", "Выберите встречи"));
      for (const item of occurrences) {
        const label = element("label", "booking-check");
        const tick = element("input");
        tick.type = "checkbox";
        tick.value = item.start;
        tick.checked = item.status === "available";
        tick.disabled = !tick.checked;
        label.append(tick, occurrenceTime(item) + " · " + (occurrenceLabels[item.status] || item.status));
        group.append(label);
      }
      const confirm = button("Забронировать выбранные даты", "primary-button", confirmSeries);
      const status = element("div", "series-status");
      const checked = () => [...group.querySelectorAll("input:checked")].map(input => input.value);
      confirm.disabled = !checked().length;
      group.addEventListener("change", () => { confirm.disabled = !checked().length; });
      preview.replaceChildren(group, confirm, status);
      const focus = group.querySelector("input:enabled") || group.querySelector("legend");
      if (focus.tagName === "LEGEND") focus.tabIndex = -1;
      focus.focus();
      let key = null;
      async function confirmSeries() {
        const selectedStarts = checked();
        if (confirm.disabled || !selectedStarts.length) return;
        key ??= requestKey();
        setBusy(true);
        group.disabled = first.disabled = until.disabled = previewButton.disabled = confirm.disabled = true;
        status.replaceChildren(message("Подтверждаем бронирования…"));
        try {
          const { series } = await request("/booking-series/confirm", {
            method: "POST", body: { ...spec, selectedStarts }, headers: { "Idempotency-Key": key },
          });
          if (!current()) return;
          const results = element("ul", "series-results");
          for (const entry of series.occurrences) {
            const result = element("li");
            result.append(element("strong", "", occurrenceLabels[entry.status] || entry.status), " · " + occurrenceTime(entry));
            if (entry.bookingId) result.append(element("small", "", "Бронь " + entry.bookingId));
            results.append(result);
          }
          form.hidden = true;
          const heading = element("h3", "slots-title", "Результат бронирования");
          heading.tabIndex = -1;
          preview.replaceChildren(heading, results,
            button("Мои брони", "secondary-button", () => navigate("bookings")));
          heading.focus();
          notify("Проверка выбранных дат завершена.");
        } catch (error) {
          if (!current()) return;
          if (error.status && error.status < 500 && error.status !== 408) {
            key = null;
            group.disabled = first.disabled = until.disabled = previewButton.disabled = false;
            status.replaceChildren(message("Серия не подтверждена. Проверьте даты ещё раз.", true));
          } else {
            status.replaceChildren(message("Подтверждение не получено. Повторите отправку тех же дат.", true));
          }
          confirm.disabled = false;
        } finally {
          if (current()) setBusy(false);
        }
      }
    } catch {
      if (current()) preview.replaceChildren(message("Не удалось получить даты серии. Проверьте период и повторите.", true));
    } finally {
      if (current()) previewButton.disabled = false;
    }
  });
}
