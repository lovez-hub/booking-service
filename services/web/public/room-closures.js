import { action, element, failure, fieldList, status, utcTime } from "./operations-ui.js";
import { meetingTime } from "./booking-time.js";
import { requestKey } from "./booking-ui.js";

function showAlternatives(target, path, request) {
  const load = async () => {
    target.replaceChildren(status("Ищем свободные комнаты…"));
    try {
      const url = new URL(path, location.origin);
      if (url.origin !== location.origin || url.pathname !== "/rooms/search") throw new Error("Invalid search URL");
      const { matches } = await request(url.pathname + url.search);
      if (!target.isConnected) return;
      if (!matches.length) {
        target.replaceChildren(status("Подходящих комнат на это время нет."));
        return;
      }
      const list = element("ul", undefined, "op-alternatives");
      for (const { room, slot } of matches) list.append(element("li", `${room.name} · ${meetingTime(slot.start, slot.end)}`));
      target.replaceChildren(list);
    } catch (error) {
      if (target.isConnected) failure(target, "Не удалось найти альтернативы.", load, error);
    }
  };
  target.replaceChildren(action("Показать альтернативы", load));
}

function affectedEntry(booking, request) {
  const entry = element("article", undefined, "op-affected");
  entry.append(element("h4", meetingTime(booking.start, booking.end)), fieldList([
    ["ID брони", booking.bookingId], ["ID слота", booking.slotId], ["ID сотрудника", booking.userId],
  ]));
  const alternatives = element("div");
  entry.append(alternatives);
  if (booking.alternativesUrl) showAlternatives(alternatives, booking.alternativesUrl, request);
  else alternatives.append(status("Поиск альтернатив доступен для предстоящих встреч."));
  return entry;
}

function affectedList(path, request) {
  const details = element("details", undefined, "op-affected-list");
  const results = element("div");
  details.append(element("summary", "Затронутые брони"), results);
  async function load() {
    results.replaceChildren(status("Загружаем затронутые брони…"));
    try {
      const { bookings } = await request(path + "/bookings");
      if (results.isConnected) results.replaceChildren(...(bookings?.length ? bookings.map(b => affectedEntry(b, request)) : [status("Затронутых активных броней нет.")]));
    } catch (error) {
      if (results.isConnected) failure(results, "Не удалось загрузить затронутые брони.", load, error);
    }
  }
  details.addEventListener("toggle", () => { if (details.open && !results.hasChildNodes()) load(); });
  return details;
}

function closureCard(closure, base, request, reload, notify) {
  const entry = element("article", undefined, "op-closure");
  const path = base + "/" + encodeURIComponent(closure.id);
  entry.append(element("h3", closure.reason), element("p", `${utcTime(closure.start)} — ${utcTime(closure.end)}`, "room-meta"), affectedList(path, request));
  const actions = element("div", undefined, "op-actions");
  const reopen = action("Снять закрытие", () => {
    const keep = action("Оставить закрытие", () => { actions.replaceChildren(reopen); reopen.focus(); });
    const confirm = action("Да, снять", async () => {
      confirm.disabled = keep.disabled = true;
      try {
        await request(path, { method: "DELETE" });
        if (!entry.isConnected) return;
        notify("Закрытие снято.");
        reload();
      } catch (error) {
        if (actions.isConnected) {
          actions.replaceChildren(status("Не удалось подтвердить снятие закрытия. Повторите попытку.", true), reopen);
          reopen.focus();
        }
      }
    });
    actions.replaceChildren(element("span", "Открыть комнату на этот период?"), keep, confirm);
    keep.focus();
  });
  actions.append(reopen);
  entry.append(actions);
  return entry;
}

function createForm(base, request, reload, notify, keys) {
  const details = element("details", undefined, "op-create");
  details.innerHTML = `<summary>Добавить закрытие</summary><form><fieldset class="admin-fields">
    <div class="admin-field-pair"><label>Начало, UTC<input name="start" type="datetime-local" max="9999-12-31T23:59" required></label>
    <label>Окончание, UTC<input name="end" type="datetime-local" max="9999-12-31T23:59" required></label></div>
    <label>Причина закрытия<textarea name="reason" rows="2" required aria-describedby="closure-reason-hint"></textarea></label>
    <p id="closure-reason-hint" class="room-meta">Эту причину увидят владельцы затронутых броней в письме и в разделе «Мои брони».</p>
    <button class="primary-button" type="submit">Создать закрытие</button></fieldset><div class="op-form-feedback"></div></form>`;
  const form = details.querySelector("form");
  const fields = form.querySelector("fieldset");
  const feedback = form.querySelector(".op-form-feedback");
  form.addEventListener("input", () => {
    for (const name of ["start", "end", "reason"]) form.elements[name].setCustomValidity("");
    feedback.replaceChildren();
  });
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (fields.disabled) return;
    const { start, end, reason } = form.elements;
    const from = new Date(start.value + "Z");
    const to = new Date(end.value + "Z");
    const why = reason.value.trim();
    if (!why || new TextEncoder().encode(why).length > 500) reason.setCustomValidity("Укажите причину длиной до 500 байт.");
    if (!Number.isFinite(from.getTime())) start.setCustomValidity("Укажите дату и время начала.");
    if (!(to > from && to > Date.now())) end.setCustomValidity("Окончание должно быть в будущем и позже начала.");
    if (!form.reportValidity()) return;
    const body = { start: from.toISOString(), end: to.toISOString(), reason: why };
    const signature = JSON.stringify([base, body]);
    const key = keys.get(signature) || requestKey();
    keys.set(signature, key);
    fields.disabled = true;
    feedback.replaceChildren(status("Сохраняем закрытие…"));
    try {
      await request(base, { method: "POST", body, headers: { "Idempotency-Key": key } });
      keys.delete(signature);
      if (!details.isConnected) return;
      form.reset();
      details.open = false;
      details.querySelector("summary").focus();
      feedback.replaceChildren();
      notify("Закрытие создано.");
      reload();
    } catch (error) {
      if (!details.isConnected) return;
      let text = "Не удалось подтвердить создание закрытия. Повторите отправку с теми же данными.";
      if (error.status === 409) text = "Данные закрытия конфликтуют с уже сохранённым интервалом. Проверьте список закрытий.";
      if (error.status === 400) text = "Проверьте границы интервала и причину закрытия.";
      feedback.replaceChildren(status(text, true));
    } finally { fields.disabled = false; }
  });
  return details;
}

export function mountClosures(body, request, notify) {
  const keys = new Map();
  const picker = element("div", undefined, "op-toolbar");
  const panel = element("div");
  body.append(picker, panel);
  function selectRoom(id) {
    const base = "/rooms/" + encodeURIComponent(id) + "/closures";
    const list = element("div", undefined, "op-closure-list");
    let generation = 0;
    async function reload() {
      const version = ++generation;
      list.replaceChildren(status("Загружаем закрытия…"));
      try {
        const { closures } = await request(base);
        if (!list.isConnected || version !== generation) return;
        if (closures?.length) list.replaceChildren(...closures.map(c => closureCard(c, base, request, reload, notify)));
        else list.replaceChildren(status("Текущих и предстоящих закрытий нет."));
      } catch (error) {
        if (list.isConnected && version === generation) failure(list, "Не удалось загрузить закрытия комнаты.", reload, error);
      }
    }
    panel.replaceChildren(createForm(base, request, reload, notify, keys), element("h2", "Текущие и предстоящие закрытия", "slots-title"), list);
    reload();
  }
  async function loadRooms() {
    picker.replaceChildren(status("Загружаем переговорные…"));
    try {
      const { rooms } = await request("/rooms/list");
      if (!picker.isConnected) return;
      if (!rooms.length) {
        picker.replaceChildren(status("В каталоге пока нет переговорных."));
        return;
      }
      const label = element("label", "Переговорная");
      const select = element("select");
      for (const room of rooms) select.add(new Option(room.name, room.id));
      select.addEventListener("change", () => selectRoom(select.value));
      label.append(select);
      picker.replaceChildren(label);
      selectRoom(select.value);
    } catch (error) {
      if (picker.isConnected) failure(picker, "Не удалось загрузить список переговорных.", loadRooms, error);
    }
  }
  loadRooms();
}
