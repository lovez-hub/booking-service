import { button, element, message, retry } from "./booking-ui.js";
import { watchConferenceLinks } from "./conference-links.js";
import { showFollowingCancellation } from "./cancel-following.js";
import { meetingTime } from "./booking-time.js";
import { showReschedule } from "./reschedule.js";
import { formatMoment } from "./availability-form.js";

export function mountBookings(root, { request, navigate, notify, alive, bookingId }) {
  root.innerHTML = `
    <header class="workspace-heading booking-heading">
      <div><h1>Мои брони</h1><p>Ваши текущие и предстоящие встречи.</p></div>
      <div class="booking-actions">
        <button class="secondary-button refresh-bookings" type="button">Обновить список</button>
        <button class="secondary-button export-calendar" type="button">Скачать календарь (.ics)</button>
      </div>
    </header>
    <div class="booking-list"></div>`;
  const list = root.querySelector(".booking-list");
  const refresh = root.querySelector(".refresh-bookings");
  const download = root.querySelector(".export-calendar");
  const readBookings = signal => request("/bookings/my?includeOngoing=true", { signal });
  const conferenceLinks = watchConferenceLinks(readBookings, updateInactiveRow);
  let version = 0;
  let clockTimer;
  const updateTimes = new Map();
  const pendingWrites = new Set();
  function bookingRequest(path, options) {
    const operation = request(path, options);
    if (options?.method === "POST") {
      pendingWrites.add(operation);
      const done = () => pendingWrites.delete(operation);
      operation.then(done, done);
    }
    return operation;
  }

  refresh.addEventListener("click", load);
  download.addEventListener("click", async () => {
    if (download.disabled) return;
    download.disabled = true;
    try {
      const data = await request("/bookings/my/calendar.ics");
      if (!alive()) return;
      const url = URL.createObjectURL(new Blob([data], { type: "text/calendar;charset=utf-8" }));
      const link = element("a");
      link.href = url;
      link.download = "room-bookings.ics";
      download.after(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 1000);
    } catch {
      if (alive()) notify("Не удалось скачать календарь. Попробуйте ещё раз.");
    } finally {
      if (alive()) download.disabled = false;
    }
  });

  function bookingRow(booking) {
    const row = element("article", "booking-item");
    row.id = "booking-" + booking.id;
    row.tabIndex = -1;
    const summary = element("div", "booking-summary");
    const dates = meetingTime(booking.start, booking.end);
    const heading = element("h2", "room-name", booking.roomName);
    heading.id = row.id + "-title";
    row.setAttribute("aria-labelledby", heading.id);
    summary.append(heading, element("p", "booking-date", dates));
    if (booking.seriesId) summary.append(element("p", "booking-hint", "Еженедельная серия"));
    const cancelled = booking.status === "cancelled";
    const state = element("span", "booking-status", cancelled ? "Отменена" : "Подтверждена");
    state.dataset.status = cancelled ? "cancelled" : "active";
    const actions = element("div", "booking-actions");
    const editor = element("div", "booking-editor");
    row.append(summary, state, actions, editor);
    if (cancelled) return row;

    const affected = Boolean(booking.closures?.length);
    if (affected) {
      const notice = element("div", "booking-closure");
      notice.append(element("h3", "", "Переговорная закрыта на время встречи"));
      for (const closure of booking.closures) {
        notice.append(element("p", "closure-reason", closure.reason), element("small", "",
          formatMoment(closure.start) + " — " + formatMoment(closure.end)));
      }
      summary.append(notice);
    }
    conferenceLinks.append(summary, booking);
    if (booking.checkedInAt) {
      const when = new Date(booking.checkedInAt).toLocaleTimeString("ru-RU", { hour: "2-digit", minute: "2-digit" });
      summary.append(element("p", "booking-hint", "Присутствие отмечено в " + when));
    }
    const start = Date.parse(booking.start);
    const end = Date.parse(booking.end);
    const path = "/bookings/" + encodeURIComponent(booking.id);
    const current = () => alive() && list.contains(row);
    const move = button(affected ? "Выбрать замену" : "Перенести", affected ? "primary-button" : "secondary-button", () => {
      actions.hidden = true;
      showReschedule(editor, booking, { request: bookingRequest, alive: current, notify, reload: load, close: () => close(move) });
    });
    const check = button("Отметить присутствие", "secondary-button", () =>
      write(check, "check-in", "Присутствие отмечено.", "Не удалось подтвердить присутствие. Повторите попытку."));
    const cancel = button("Отменить бронь", "secondary-button", () => {
      actions.hidden = true;
      if (booking.seriesId && Date.now() < start) {
        const group = element("div", "booking-actions");
        const keep = button("Оставить бронь", "secondary-button", () => close(cancel));
        group.append(element("span", "cancel-prompt", "Какие встречи отменить?"), keep,
          button("Только эту встречу", "secondary-button", confirmSingle),
          button("Эту и все следующие", "secondary-button", () =>
            showFollowingCancellation(editor, path + "/cancel-following", {
              request: bookingRequest, alive: current, notify, close: () => close(cancel), reload: reloadAfterWrite,
            })));
        editor.replaceChildren(group);
        keep.focus();
      } else {
        confirmSingle();
      }
    });
    function confirmSingle() {
      const keep = button("Оставить бронь", "secondary-button", () => close(cancel));
      const confirm = button("Да, отменить", "secondary-button", () =>
        write(confirm, "cancel", "Бронь отменена.", "Не удалось подтвердить отмену. Повторите попытку."));
      const group = element("div", "booking-actions");
      group.append(element("span", "cancel-prompt", "Отменить эту встречу?"), keep, confirm);
      editor.replaceChildren(group);
      keep.focus();
    }
    actions.append(check, move, cancel);
    const sync = now => {
      check.hidden = Boolean(booking.checkedInAt) || now < start || now >= end;
      move.hidden = now >= start;
      return now < start ? start : now < end ? end : Infinity;
    };
    updateTimes.set(booking.id, sync);
    function close(focus) {
      editor.replaceChildren();
      actions.hidden = false;
      focus.focus();
    }
    async function write(trigger, operation, success, failure) {
      if (trigger.disabled) return;
      const controls = row.querySelectorAll("button");
      for (const control of controls) control.disabled = true;
      try {
        await bookingRequest(path + "/" + operation, { method: "POST" });
        if (!current()) return;
        notify(success);
        await reloadAfterWrite();
      } catch (error) {
        if (!current()) return;
        if (error.code === "CHECK_IN_UNAVAILABLE" || error.code === "BOOKING_NOT_FOUND") {
          notify("Действие больше недоступно. Список броней обновлён.");
          await load();
          return;
        }
        notify(failure);
        for (const control of controls) control.disabled = false;
        trigger.focus();
      }
    }
    return row;
  }

  function showEmptyList() {
    list.replaceChildren(element("p", "workspace-empty", "Предстоящих встреч пока нет."),
      button("Выбрать переговорную", "primary-button", () => navigate("rooms")));
  }

  function updateInactiveRow(id, booking) {
    // Let a local write finish and refresh the view before replacing its editor.
    if (pendingWrites.size) return false;
    const row = document.getElementById("booking-" + id);
    if (!row || !list.contains(row)) return true;
    const hadFocus = row.contains(document.activeElement);
    updateTimes.delete(id);
    if (!updateTimes.size) clearTimeout(clockTimer);
    if (booking?.status === "cancelled") {
      const cancelled = bookingRow(booking);
      row.replaceWith(cancelled);
      if (hadFocus) {
        cancelled.focus();
        notify("Встреча уже отменена.");
      }
    } else {
      row.remove();
      if (!list.querySelector(".booking-item")) showEmptyList();
      if (hadFocus) {
        refresh.focus();
        notify("Встреча больше не входит в список текущих и предстоящих.");
      }
    }
    return true;
  }

  function updateClock() {
    const now = Date.now();
    let next = Infinity;
    for (const sync of updateTimes.values()) next = Math.min(next, sync(now));
    if (Number.isFinite(next)) clockTimer = setTimeout(updateClock, Math.min(next - now, 2_147_483_647));
  }

  async function reloadAfterWrite() {
    await load();
    if (alive()) refresh.focus();
  }

  async function load() {
    const revision = ++version;
    conferenceLinks.reset();
    updateTimes.clear();
    clearTimeout(clockTimer);
    refresh.disabled = true;
    list.replaceChildren(message("Загружаем брони…"));
    try {
      if (pendingWrites.size) await Promise.allSettled([...pendingWrites]);
      if (!alive() || revision !== version) return;
      const { bookings } = await readBookings();
      if (!alive() || revision !== version) return;
      if (bookings.length) {
        list.replaceChildren(...bookings.map(bookingRow));
        updateClock();
      } else {
        showEmptyList();
      }
      if (bookingId) {
        const target = document.getElementById("booking-" + bookingId);
        if (target) target.focus();
        else list.prepend(message("В ваших текущих и предстоящих встречах этой брони нет."));
        bookingId = null;
      }
    } catch {
      if (alive() && revision === version) retry(list, "Не удалось загрузить ваши брони.", load);
    } finally {
      if (alive() && revision === version) refresh.disabled = false;
    }
  }
  load();
  return () => {
    clearTimeout(clockTimer);
    conferenceLinks.dispose();
  };
}
