import { localDateValue, meetingTime, timeRange, zoneLabel } from "./booking-time.js";
import { availableSlots, element, button, message, retry, requestKey } from "./booking-ui.js";
import { mountBookings } from "./booking-actions.js";
import { mountSeries } from "./series.js";

const seatCount = new Intl.PluralRules("ru-RU");

function roomMeta(room) {
  const details = [];
  if (room.building) details.push(room.building);
  if (room.capacity != null) {
    const form = seatCount.select(room.capacity);
    const seats = { one: "место", few: "места", many: "мест" };
    details.push(room.capacity + " " + (seats[form] || "места"));
  }
  return details.join(" · ");
}

function mountRooms(root, { request, role, notify, navigate, alive, selection }) {
  root.innerHTML = `
    <header class="workspace-heading"><h1>Переговорные</h1><p>Выберите комнату и время встречи.</p></header>
    <div class="workspace-grid">
      <section class="room-catalog" aria-label="Каталог переговорных">
        <label class="room-search"><span>Поиск переговорной</span>
          <input type="search" placeholder="Название, корпус, оборудование" autocomplete="off">
        </label>
        <div class="room-list" aria-label="Комнаты"></div>
      </section>
      <section class="schedule-panel" aria-label="Расписание комнаты" hidden></section>
    </div>`;
  const search = root.querySelector("input");
  const list = root.querySelector(".room-list");
  const panel = root.querySelector(".schedule-panel");
  const keys = new Map();
  let rooms = [];
  let selectedRoom = null;
  let target = selection?.roomId ? selection : null;
  let day = localDateValue(Number.isFinite(Date.parse(target?.start)) ? new Date(target.start) : new Date());
  let revision = 0;

  function displayRooms() {
    const query = search.value.trim().toLocaleLowerCase("ru");
    const matches = rooms.filter(room => [room.name, room.building, room.description, ...(room.equipment || [])]
      .some(value => value?.toLocaleLowerCase("ru").includes(query)));
    if (!matches.length) {
      revision++;
      selectedRoom = null;
      panel.hidden = true;
      if (target && !rooms.length) {
        target = null;
        notify("Комната из результатов поиска больше недоступна.");
      }
      list.replaceChildren(element("p", "workspace-empty", rooms.length
        ? "По вашему запросу комнат нет. Попробуйте другое название или корпус."
        : "В каталоге пока нет переговорных. Комнаты добавляет администратор."));
      return;
    }

    const selection = matches.find(room => room.id === (target?.roomId || selectedRoom?.id)) || matches[0];
    if (target && selection.id !== target.roomId) {
      target = null;
      notify("Комната из результатов поиска больше недоступна.");
    }
    list.replaceChildren(...matches.map(room => {
      const option = button("", "room-option", () => selectRoom(room));
      option.dataset.roomId = room.id;
      option.setAttribute("aria-pressed", String(room.id === selection.id));
      const marker = element("span", "room-marker");
      marker.setAttribute("aria-hidden", "true");
      const label = element("span", "room-text");
      label.append(element("span", "room-name", room.name));
      const meta = roomMeta(room);
      if (meta) label.append(element("span", "room-meta", meta));
      option.append(marker, label);
      return option;
    }));
    if (selection.id !== selectedRoom?.id) selectRoom(selection);
  }

  function selectRoom(room) {
    if (room.id === selectedRoom?.id) return;
    if (target && target.roomId !== room.id) target = null;
    selectedRoom = room;
    for (const option of list.querySelectorAll(".room-option")) {
      option.setAttribute("aria-pressed", String(option.dataset.roomId === room.id));
    }
    panel.hidden = false;
    panel.innerHTML = `
      <h2 class="schedule-title"></h2>
      <div class="room-details"></div>
      <label class="date-field"><span>Дата встречи</span><input type="date" required></label>
      <div class="schedule-slots"></div>`;
    panel.querySelector("h2").textContent = room.name;
    const details = panel.querySelector(".room-details");
    if (room.description) details.append(element("p", "room-description", room.description));
    const tags = [roomMeta(room), ...(room.equipment || [])].filter(Boolean);
    if (tags.length) {
      const row = element("div", "room-tags");
      row.append(...tags.map(tag => element("span", "", tag)));
      details.append(row);
    }
    const date = panel.querySelector("input");
    date.value = day;
    date.min = "0001-01-02";
    date.max = "9999-12-30";
    const schedule = panel.querySelector(".schedule-slots");
    const refresh = () => {
      revision++;
      if (!date.validity.valid) {
        schedule.replaceChildren(message("Введите дату для просмотра расписания."));
        return;
      }
      if (target?.start && localDateValue(new Date(target.start)) !== date.value) target = null;
      day = date.value;
      loadSlots(schedule, room, day, revision);
    };
    date.addEventListener("change", refresh);
    refresh();
  }

  async function loadSlots(schedule, room, value, version) {
    const current = () => alive() && version === revision;
    const reload = () => loadSlots(schedule, room, value, ++revision);
    schedule.replaceChildren(message("Загружаем свободное время…"));
    try {
      const { start, end, slots, startedSlots } = await availableSlots(request, room.id, value);
      if (!current()) return;
      const wanted = target;
      target = null;
      if (wanted?.slotId && !slots.some(slot => slot.id === wanted.slotId)) notify("Выбранное время уже недоступно.");
      const pastDay = end.getTime() <= Date.now();
      const title = element("h3", "slots-title", pastDay ? "Интервалы без активной брони" : "Свободное время");
      const offsetChanges = start.getTimezoneOffset() !== new Date(end.getTime() - 1).getTimezoneOffset();
      const displayTime = slot => timeRange(slot.start, slot.end, offsetChanges);
      const zone = element("p", "room-meta", "Ваш часовой пояс · " +
        (offsetChanges ? Intl.DateTimeFormat().resolvedOptions().timeZone : zoneLabel(start)));
      schedule.replaceChildren(title, zone);
      if (startedSlots.length) {
        const times = element("div", "slot-grid");
        times.append(...startedSlots.map(slot => element("span", "slot-option", displayTime(slot))));
        if (pastDay) schedule.append(times);
        else {
          const history = element("details", "started-slots");
          history.append(element("summary", "", "Уже начавшиеся интервалы без активной брони"), times);
          schedule.append(history);
        }
      }
      if (pastDay) {
        if (!startedSlots.length) schedule.append(message("За выбранную дату таких интервалов нет."));
        return;
      }
      if (!slots.length) {
        schedule.append(element("p", "workspace-empty", "На эту дату свободного времени нет. Выберите другой день или комнату."));
      }
      const grid = element("div", "slot-grid");
      schedule.append(grid);
      if (role !== "user") {
        for (const slot of slots) {
          const item = element("span", "slot-option", displayTime(slot));
          if (slot.id === wanted?.slotId) item.setAttribute("aria-current", "time");
          grid.append(item);
        }
        return;
      }
      const editor = element("div", "slot-editor");
      schedule.append(editor);
      let busy = false;
      for (const slot of slots) {
        const choice = button(displayTime(slot), "slot-option", () => chooseSlot(slot, choice));
        choice.setAttribute("aria-pressed", "false");
        grid.append(choice);
      }
      const index = slots.findIndex(slot => slot.id === wanted?.slotId);
      chooseSlot(slots[index], grid.children[index]);

      function chooseSlot(slot, choice) {
        if (busy) return;
        for (const item of grid.children) item.setAttribute("aria-pressed", String(item === choice));
        editor.replaceChildren();
        const actions = element("div", "slot-actions booking-single");
        const conference = element("input");
        conference.type = "checkbox";
        const label = element("label", "booking-check");
        label.append(conference, "Добавить ссылку на видеовстречу");
        const single = button("Забронировать", "primary-button", createBooking);
        const feedback = element("div", "slot-feedback");
        actions.append(label, single, feedback);
        const series = element("details", "booking-series");
        series.append(element("summary", "", "Еженедельная встреча"));
        const seriesBody = element("div", "series-body");
        series.append(seriesBody);
        if (slot) editor.append(actions);
        editor.append(series);
        series.addEventListener("toggle", () => { actions.hidden = series.open; });
        const isCurrent = () => current() && editor.contains(series);
        function setBusy(value) {
          busy = value;
          for (const item of grid.children) item.disabled = value;
        }
        const suggestedStart = Math.max(new Date(value + "T09:00").getTime(), Math.ceil((Date.now() + 60_000) / 60_000) * 60_000);
        mountSeries(seriesBody, {
          request, roomId: room.id, start: slot?.start || slots[0]?.start || new Date(suggestedStart).toISOString(),
          isCurrent, setBusy, navigate, notify,
        });
        async function createBooking() {
          if (busy) return;
          setBusy(true);
          single.disabled = conference.disabled = true;
          series.hidden = true;
          single.textContent = "Бронируем…";
          const identity = slot.id + ":" + conference.checked;
          const key = keys.get(identity) || requestKey();
          keys.set(identity, key);
          try {
            await request("/bookings/create", { method: "POST", body: { slotId: slot.id, createConferenceLink: conference.checked },
              headers: { "Idempotency-Key": key } });
            keys.delete(identity);
            if (!alive()) return;
            notify("Забронировано: " + room.name + ", " + meetingTime(slot.start, slot.end));
            if (isCurrent()) navigate("bookings");
          } catch (error) {
            if (!isCurrent()) return;
            if ([400, 404, 409].includes(error.status)) {
              keys.delete(identity);
              notify("Это время уже недоступно. Выберите другой интервал.");
              await reload();
              return;
            }
            feedback.replaceChildren(message("Подтверждение не получено. Повторите бронирование или проверьте раздел «Мои брони».", true));
            single.disabled = false;
            single.textContent = "Повторить бронирование";
          } finally {
            if (isCurrent()) setBusy(false);
          }
        }
      }
    } catch {
      if (current()) retry(schedule, "Не удалось загрузить свободное время.", reload);
    }
  }

  async function loadRooms() {
    search.disabled = true;
    list.replaceChildren(message("Загружаем комнаты…"));
    try {
      const response = await request("/rooms/list");
      if (!alive()) return;
      rooms = response.rooms;
      search.disabled = !rooms.length;
      displayRooms();
    } catch {
      if (alive()) retry(list, "Не удалось загрузить каталог переговорных.", loadRooms);
    }
  }
  search.addEventListener("input", displayRooms);
  loadRooms();
}

export function mountWorkspace(container, { request, role, notify, initialView, navigate, selection, bookingId }) {
  const workspace = element("div", "workspace");
  container.replaceChildren(workspace);
  let active = true;
  const options = { request, role, notify, navigate, selection, bookingId, alive: () => active };
  const dispose = initialView === "bookings" && role === "user" ? mountBookings(workspace, options) : mountRooms(workspace, options);
  return () => { active = false; dispose?.(); };
}
