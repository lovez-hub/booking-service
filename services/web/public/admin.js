const weekdays = [
  ["Пн", "Понедельник"], ["Вт", "Вторник"], ["Ср", "Среда"], ["Чт", "Четверг"],
  ["Пт", "Пятница"], ["Сб", "Суббота"], ["Вс", "Воскресенье"],
];
const bytes = new TextEncoder();

function node(tag, className, text) {
  const item = document.createElement(tag);
  if (className) item.className = className;
  if (text !== undefined) item.textContent = text;
  return item;
}

function action(label, className, callback) {
  const item = node("button", className, label);
  item.type = "button";
  item.addEventListener("click", callback);
  return item;
}

function note(text, error = false) {
  const item = node("p", error ? "workspace-error" : "workspace-status", text);
  item.setAttribute("role", error ? "alert" : "status");
  return item;
}

function roomSummary(room) {
  const parts = [];
  if (room.building) parts.push(room.building);
  if (room.capacity != null) parts.push("Вместимость: " + room.capacity);
  return parts.join(" · ");
}

function roomInput(form) {
  const { roomName, capacity, building, description, equipment } = form.elements;
  const tags = equipment.value.split(/\r?\n/).map(tag => tag.trim()).filter(Boolean);
  roomName.setCustomValidity(!roomName.value.trim() ? "Введите название комнаты." : "");
  capacity.setCustomValidity(capacity.value && !Number.isSafeInteger(capacity.valueAsNumber)
    ? "Введите целое число мест." : "");
  building.setCustomValidity(bytes.encode(building.value.trim()).length > 128 ? "Корпус должен занимать до 128 байт." : "");
  equipment.setCustomValidity(tags.length > 12 || tags.some(tag => bytes.encode(tag).length > 48 || /[\u0000-\u001f\u007f]/.test(tag))
    ? "Укажите до 12 позиций. Каждая может содержать до 48 байт текста." : "");
  if (!form.reportValidity()) return null;
  return {
    name: roomName.value.trim(), description: description.value.trim() || null,
    capacity: capacity.value === "" ? null : capacity.valueAsNumber,
    building: building.value.trim() || undefined, equipment: tags,
  };
}

function sameSchedule(left, right) {
  return left.roomId === right.roomId && left.startTime === right.startTime && left.endTime === right.endTime
    && [...left.daysOfWeek].sort().join() === [...right.daysOfWeek].sort().join();
}

export function mountAdmin(container, { request, notify }) {
  const root = node("div", "workspace admin");
  root.innerHTML = `
    <header class="workspace-heading admin-header">
      <div><h1>Управление переговорными</h1><p>Комнаты и часы, доступные для бронирования.</p></div>
      <button type="button" class="primary-button add-room" aria-haspopup="dialog">Добавить комнату</button>
    </header>
    <div class="admin-notice"></div>
    <div class="workspace-grid admin-grid">
      <section class="room-catalog" aria-label="Список комнат">
        <h2 class="admin-list-title">Комнаты</h2><div class="room-list"></div>
      </section>
      <section class="schedule-panel" aria-label="Настройка расписания" hidden></section>
    </div>
    <dialog class="admin-dialog" aria-labelledby="create-room-title">
      <h2 id="create-room-title">Новая комната</h2>
      <form class="admin-room-form">
        <fieldset class="admin-fields">
          <label>Название<input name="roomName" type="text" required autofocus></label>
          <div class="admin-field-pair">
            <label>Вместимость<input name="capacity" type="number" step="1" min="0"></label>
            <label>Корпус<input name="building" type="text"></label>
          </div>
          <label>Описание<textarea name="description" rows="2"></textarea></label>
          <label>Оборудование<textarea name="equipment" rows="2" aria-describedby="equipment-help"></textarea></label>
          <p id="equipment-help" class="admin-hint">По одной позиции на строку.</p>
        </fieldset>
        <div class="admin-room-feedback" aria-live="polite"></div>
        <div class="admin-actions">
          <button type="submit" class="primary-button">Создать комнату</button>
          <button type="button" class="secondary-button close-room">Закрыть</button>
        </div>
      </form>
    </dialog>`;
  container.replaceChildren(root);
  const list = root.querySelector(".room-list");
  const panel = root.querySelector(".schedule-panel");
  const boardNotice = root.querySelector(".admin-notice");
  const dialog = root.querySelector("dialog");
  const form = root.querySelector(".admin-room-form");
  const add = root.querySelector(".add-room");
  const create = form.querySelector('[type="submit"]');
  const fields = form.querySelector("fieldset");
  const roomFeedback = root.querySelector(".admin-room-feedback");
  let active = true;
  let listVersion = 0;
  let scheduleVersion = 0;
  let rooms = [];
  let selected = null;
  let creating = false;
  let listLoaded = false;
  let needsRoomCheck = false;
  const saving = new Map();

  add.addEventListener("click", () => {
    roomFeedback.replaceChildren();
    dialog.showModal();
  });
  root.querySelector(".close-room").addEventListener("click", () => dialog.close());
  form.addEventListener("input", event => event.target.setCustomValidity?.(""));
  form.addEventListener("submit", async event => {
    event.preventDefault();
    if (creating) return;
    const body = roomInput(form);
    if (!body) return;
    creating = true;
    fields.disabled = create.disabled = add.disabled = true;
    create.textContent = "Создаём…";
    roomFeedback.replaceChildren();
    try {
      const { room } = await request("/rooms/create", { method: "POST", body });
      if (!active) return;
      // Discard any catalog response that started before the insert.
      listVersion++;
      rooms = [...rooms.filter(item => item.id !== room.id), room];
      boardNotice.replaceChildren();
      form.reset();
      dialog.close();
      renderList(room.id);
      list.querySelector('[aria-pressed="true"]')?.focus();
      notify("Комната создана.");
      if (!listLoaded) await loadRooms();
    } catch (error) {
      if (!active) return;
      if (error.status && error.status < 500 && error.status !== 408) {
        roomFeedback.replaceChildren(note("Не удалось создать комнату. Проверьте поля и попробуйте ещё раз.", true));
      } else {
        // The create endpoint has no idempotency key. Read the catalog before offering a new write.
        needsRoomCheck = true;
        dialog.close();
        form.reset();
        boardNotice.replaceChildren(note("Подтверждение не получено. Проверьте список комнат перед повторным созданием.", true));
        await loadRooms();
      }
    } finally {
      if (active) {
        creating = false;
        fields.disabled = create.disabled = false;
        add.disabled = needsRoomCheck;
        create.textContent = "Создать комнату";
      }
    }
  });

  function renderList(id) {
    list.replaceChildren();
    if (!rooms.length) {
      selected = null;
      scheduleVersion++;
      panel.hidden = true;
      list.append(node("p", "workspace-empty", "Пока нет переговорных. Добавьте первую комнату."));
      return;
    }
    const next = rooms.find(room => room.id === id) || rooms[0];
    for (const room of rooms) {
      const choice = action("", "room-option", () => {
        if (selected?.id !== room.id) selectRoom(room);
      });
      choice.dataset.roomId = room.id;
      const marker = node("span", "room-marker");
      marker.setAttribute("aria-hidden", "true");
      const text = node("span", "room-text");
      text.append(node("span", "room-name", room.name));
      const meta = roomSummary(room);
      if (meta) text.append(node("span", "room-meta", meta));
      choice.append(marker, text);
      list.append(choice);
    }
    selectRoom(next);
  }

  async function loadRooms() {
    const version = ++listVersion;
    list.replaceChildren(note("Загружаем комнаты…"));
    scheduleVersion++;
    panel.hidden = true;
    try {
      const response = await request("/rooms/list");
      if (!active || version !== listVersion) return;
      rooms = response.rooms;
      listLoaded = true;
      needsRoomCheck = false;
      add.disabled = creating;
      renderList(selected?.id);
    } catch {
      if (active && version === listVersion) list.replaceChildren(note("Не удалось загрузить список комнат.", true),
        action("Обновить список", "secondary-button", loadRooms));
    }
  }

  async function selectRoom(room) {
    selected = room;
    const version = ++scheduleVersion;
    const current = () => active && version === scheduleVersion;
    for (const choice of list.querySelectorAll(".room-option")) choice.setAttribute("aria-pressed", String(choice.dataset.roomId === room.id));
    panel.hidden = false;
    panel.replaceChildren(node("h2", "schedule-title", room.name));
    if (room.description) panel.append(node("p", "room-description", room.description));
    if (room.equipment?.length) {
      const tags = node("div", "room-tags");
      tags.append(...room.equipment.map(tag => node("span", "", tag)));
      panel.append(tags);
    }
    const section = node("div", "admin-schedule");
    panel.append(section);
    const path = "/rooms/" + encodeURIComponent(room.id) + "/schedule";
    const reload = () => selectRoom(room);
    const show = (schedule, focus = false) => {
      showSchedule(section, schedule, () => edit(schedule));
      if (focus) section.querySelector("button").focus();
    };
    const edit = original => scheduleForm(section, room.id, path, original, { current, reload, show });
    section.replaceChildren(note("Загружаем расписание…"));
    try {
      if (saving.has(room.id)) await saving.get(room.id).catch(() => {});
      if (!current()) return;
      const { schedule } = await request(path);
      if (current()) show(schedule);
    } catch (error) {
      if (!current()) return;
      if (error.status === 404 && error.code === "SCHEDULE_NOT_FOUND") {
        edit(null);
      } else {
        section.replaceChildren(note("Не удалось загрузить расписание.", true), action("Обновить расписание", "secondary-button", reload));
      }
    }
  }

  function scheduleForm(section, roomId, path, original, { current, reload, show }) {
    section.innerHTML = `
      <h3 class="slots-title">Расписание комнаты</h3>
      <p class="admin-hint"></p>
      <form class="admin-schedule-form">
        <fieldset class="admin-fields">
          <fieldset class="admin-weekdays"><legend>Дни недели</legend><div class="admin-day-options"></div></fieldset>
          <div class="admin-field-pair">
            <label>Начало, UTC<input name="startTime" type="time" required value="09:00"></label>
            <label>Окончание, UTC<input name="endTime" type="time" required value="18:00"></label>
          </div>
        </fieldset>
        <div class="admin-schedule-feedback"></div>
        <div class="admin-actions"><button type="submit" class="primary-button"></button></div>
      </form>`;
    const form = section.querySelector("form");
    const fields = form.querySelector(".admin-fields");
    const submit = form.querySelector('[type="submit"]');
    const feedback = form.querySelector(".admin-schedule-feedback");
    const dayOptions = form.querySelector(".admin-day-options");
    const submitLabel = original ? "Сохранить изменения" : "Создать расписание";
    submit.textContent = submitLabel;
    section.querySelector(".admin-hint").textContent = original
      ? "Слоты длятся 30 минут. Чтобы закрыть комнату для бронирования, снимите все дни."
      : "Расписание ещё не задано. В выбранные дни сотрудники смогут бронировать интервалы по 30 минут.";
    if (original) {
      form.elements.startTime.value = original.startTime;
      form.elements.endTime.value = original.endTime;
      form.querySelector(".admin-actions").append(action("Отменить правку", "secondary-button", () => show(original, true)));
    }
    weekdays.forEach(([short, full], index) => {
      const label = node("label", "admin-day");
      const input = node("input");
      input.type = "checkbox";
      input.name = "day";
      input.value = String(index + 1);
      input.checked = original ? original.daysOfWeek.includes(index + 1) : index < 5;
      input.setAttribute("aria-label", full);
      label.append(input, node("span", "", short));
      dayOptions.append(label);
    });
    if (original) dayOptions.querySelector("input").focus();
    form.addEventListener("input", () => form.elements.endTime.setCustomValidity(""));
    form.addEventListener("submit", async event => {
      event.preventDefault();
      if (submit.disabled) return;
      const { startTime, endTime } = form.elements;
      endTime.setCustomValidity(startTime.value >= endTime.value ? "Окончание должно быть позже начала." : "");
      if (!form.reportValidity()) return;
      const body = { roomId, startTime: startTime.value, endTime: endTime.value, daysOfWeek: new FormData(form).getAll("day").map(Number) };
      fields.disabled = submit.disabled = true;
      const cancel = form.querySelector('.admin-actions [type="button"]');
      if (cancel) cancel.disabled = true;
      submit.textContent = "Сохраняем…";
      feedback.replaceChildren();
      const operation = request(original ? path : path + "/create", { method: original ? "PUT" : "POST", body });
      saving.set(roomId, operation);
      try {
        const { schedule } = await operation;
        if (!current()) return;
        show(schedule, true);
        notify(original ? "Расписание обновлено." : "Расписание создано.");
      } catch (error) {
        if (!current()) return;
        if (!error.status || error.status >= 500 || error.status === 408 || error.code === "SCHEDULE_EXISTS") {
          try {
            const { schedule } = await request(path);
            if (!current()) return;
            show(schedule, true);
            notify(sameSchedule(body, schedule) ? "Расписание сохранено." : "Загружено действующее расписание.");
            return;
          } catch (readError) {
            if (!current()) return;
            if (readError.code !== "SCHEDULE_NOT_FOUND") {
              feedback.replaceChildren(note("Не удалось проверить сохранение.", true), action("Обновить расписание", "secondary-button", reload));
              return;
            }
          }
        }
        const message = error.code === "SCHEDULE_CONFLICT"
          ? "Изменения не сохранены. Выбранные дни или часы затрагивают действующую бронь."
          : "Расписание не сохранено. Проверьте дни и часы и повторите попытку.";
        feedback.replaceChildren(note(message, true));
        fields.disabled = submit.disabled = false;
        if (cancel) cancel.disabled = false;
        submit.textContent = submitLabel;
      } finally {
        if (saving.get(roomId) === operation) saving.delete(roomId);
      }
    });
  }

  function showSchedule(section, schedule, edit) {
    section.replaceChildren(node("h3", "slots-title", "Действующее расписание"));
    const days = node("div", "admin-current-days");
    for (const index of schedule.daysOfWeek) days.append(node("span", "", weekdays[index - 1][0]));
    if (!days.children.length) days.append(node("p", "admin-hint", "Рабочие дни не выбраны."));
    section.append(days, node("p", "admin-hours", schedule.startTime + "–" + schedule.endTime + " UTC"),
      action("Изменить расписание", "secondary-button", edit));
  }

  loadRooms();
  return () => {
    active = false;
    if (dialog.open) dialog.close();
  };
}
