import { availableSlots, button, element, message } from "./booking-ui.js";
import { localDateValue, meetingTime, timeRange } from "./booking-time.js";
import { criteriaQuery, filterFields, readCriteria } from "./availability-form.js";

export async function showReschedule(host, booking, { request, alive, notify, reload, close }) {
  const form = element("form", "move-form");
  form.innerHTML = `
    <h3 class="slots-title">Перенести встречу</h3>
    <fieldset class="move-fields">
      <label>Переговорная<select name="room" required></select></label>
      <label>Новая дата<input name="day" type="date" required></label>
      <label>Свободное время<select name="slot" required></select></label>
      <details class="move-criteria">
        <summary>Требования к запасной комнате</summary>
        <div class="criteria-panel">${filterFields}</div>
      </details>
    </fieldset>
    <div class="move-feedback"></div>
    <div class="booking-actions"><button type="submit" class="primary-button">Подтвердить перенос</button></div>`;
  host.replaceChildren(form);
  const current = () => alive() && host.contains(form);
  const fields = form.querySelector("fieldset");
  const feedback = form.querySelector(".move-feedback");
  const submit = form.querySelector('[type="submit"]');
  const dismiss = button("Закрыть", "secondary-button", close);
  form.querySelector(".booking-actions").append(dismiss);
  const { room, day, slot } = form.elements;
  const replacementPath = booking.closures?.length && booking.alternativesUrl?.startsWith("/rooms/search?")
    ? booking.alternativesUrl : null;
  if (replacementPath) {
    const params = new URL(replacementPath, location.origin).searchParams;
    form.elements.capacity.value = params.get("minCapacity") || "";
    form.elements.building.value = params.get("building") || "";
    form.elements.equipment.value = params.getAll("equipment").join("\n");
  }
  for (const input of form.querySelectorAll(".move-criteria input, .move-criteria textarea")) {
    input.addEventListener("input", () => input.setCustomValidity(""));
  }
  const now = new Date();
  day.min = localDateValue(now);
  day.max = "9999-12-30";
  day.value = localDateValue(new Date(booking.start));
  let version = 0;
  fields.disabled = submit.disabled = true;
  feedback.replaceChildren(message("Загружаем комнаты…"));
  try {
    const { rooms } = await request("/rooms/list");
    if (!current()) return;
    for (const item of rooms) {
      const option = new Option(item.name + (item.building ? " · " + item.building : ""), item.id);
      room.add(option);
    }
    if (rooms.some(item => item.id === booking.roomId)) room.value = booking.roomId;
    if (!rooms.length) {
      feedback.replaceChildren(message("Нет переговорных для переноса."));
      return;
    }
  } catch {
    if (current()) feedback.replaceChildren(message("Не удалось загрузить комнаты.", true),
      button("Повторить", "secondary-button", () => showReschedule(host, booking, { request, alive, notify, reload, close })));
    return;
  }
  fields.disabled = false;
  room.focus();
  async function loadTimes(preferredId) {
    const revision = ++version;
    slot.replaceChildren();
    submit.disabled = slot.disabled = true;
    if (!day.validity.valid) {
      feedback.replaceChildren(message("Выберите сегодняшнюю или будущую дату."));
      return;
    }
    feedback.replaceChildren(message("Загружаем свободное время…"));
    try {
      const { slots } = await availableSlots(request, room.value, day.value);
      if (!current() || version !== revision) return;
      for (const item of slots) {
        if (item.id !== booking.slotId) slot.add(new Option(timeRange(item.start, item.end, true), item.id));
      }
      if (!slot.options.length) {
        feedback.replaceChildren(message("Свободных интервалов нет. Выберите другую комнату или дату."));
        return;
      }
      slot.disabled = false;
      if (typeof preferredId === "string") {
        slot.value = preferredId;
        if (!slot.value) {
          feedback.replaceChildren(message("Этот вариант уже недоступен. Выберите другой интервал.", true));
          slot.focus();
          return;
        }
      }
      feedback.replaceChildren();
      submit.disabled = false;
      if (typeof preferredId === "string") submit.focus();
    } catch {
      if (current() && version === revision) feedback.replaceChildren(message("Не удалось получить интервалы.", true),
        button("Повторить", "secondary-button", loadTimes));
    }
  }
  room.addEventListener("change", loadTimes);
  day.addEventListener("change", loadTimes);
  slot.addEventListener("change", () => { submit.disabled = !slot.value; });
  async function showAlternatives(path) {
    const revision = ++version;
    const forClosure = replacementPath === path;
    submit.disabled = slot.disabled = true;
    slot.replaceChildren();
    feedback.replaceChildren(message(forClosure ? "Ищем замену на время встречи…" : "Интервал уже занят. Ищем ближайшие варианты…"));
    try {
      const { matches } = await request(path);
      if (!current() || version !== revision) return;
      const choices = element("div", "move-alternatives");
      for (const match of matches) {
        const label = match.room.name + " · " + meetingTime(match.slot.start, match.slot.end);
        choices.append(button(label, "secondary-button", () => {
          if (![...room.options].some(option => option.value === match.room.id)) room.add(new Option(match.room.name, match.room.id));
          room.value = match.room.id;
          day.value = localDateValue(new Date(match.slot.start));
          loadTimes(match.slot.id);
        }));
      }
      let notice = matches.length ? "Интервал уже занят. Выберите ближайший вариант." : "Интервал уже занят. Ближайших вариантов нет.";
      if (forClosure) notice = matches.length ? "Выберите свободную комнату на то же время." : "На это время подходящих комнат нет.";
      feedback.replaceChildren(message(notice + " Исходная бронь сохранена."), choices,
        button("Выбрать другое время", "secondary-button", () => loadTimes()));
    } catch {
      if (current() && version === revision) feedback.replaceChildren(message("Не удалось загрузить ближайшие варианты. Исходная бронь сохранена.", true),
        button("Повторить поиск", "secondary-button", () => showAlternatives(path)),
        button("Выбрать другое время", "secondary-button", () => loadTimes()));
    }
  }
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (submit.disabled || !form.reportValidity()) return;
    const criteria = readCriteria(form, false);
    if (!criteria) return;
    const query = criteriaQuery(criteria);
    const path = "/bookings/" + encodeURIComponent(booking.id) + "/reschedule" + (query ? "?" + query : "");
    const body = { fromSlotId: booking.slotId, slotId: slot.value };
    submit.disabled = fields.disabled = dismiss.disabled = true;
    feedback.replaceChildren(message("Переносим встречу…"));
    try {
      await request(path, { method: "POST", body });
      if (!current()) return;
      notify("Встреча перенесена.");
      await reload();
    } catch (error) {
      if (!current()) return;
      dismiss.disabled = false;
      if (error.code === "BOOKING_CHANGED" || error.code === "BOOKING_INACTIVE") {
        notify("Бронь уже изменилась. Загружено её текущее состояние.");
        await reload();
      } else if (error.code === "SLOT_ALREADY_BOOKED" && error.alternativePath) {
        fields.disabled = false;
        await showAlternatives(error.alternativePath);
      } else if ([400, 404, 409].includes(error.status)) {
        fields.disabled = false;
        notify("Перенос не выполнен. Выберите другой свободный интервал.");
        await loadTimes();
      } else {
        feedback.replaceChildren(message("Подтверждение не получено. Повторите перенос на выбранное время.", true));
        submit.textContent = "Повторить перенос";
        submit.disabled = false;
      }
    }
  });
  if (replacementPath) await showAlternatives(replacementPath);
  else await loadTimes();
}
