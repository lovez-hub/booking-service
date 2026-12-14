import { mountClosures } from "./room-closures.js";
import { action, element, failure, fieldList, status, utcTime } from "./operations-ui.js";
import { conferenceURL } from "./booking-ui.js";

function conferenceLink(value) {
  if (!value) return null;
  const url = conferenceURL(value);
  if (!url) return "Ссылка недоступна";
  const link = element("a", "Открыть конференцию");
  link.href = url;
  link.rel = "noreferrer";
  return link;
}

function bookingEntry(booking) {
  const entry = element("details", undefined, "op-booking");
  const summary = element("summary");
  const statusText = booking.status === "active" ? "Активна" : booking.status === "cancelled" ? "Отменена" : booking.status;
  const badge = element("span", statusText, "booking-status");
  badge.dataset.status = booking.status;
  summary.append(element("span", booking.roomName || booking.roomId || booking.id), element("time", utcTime(booking.start || booking.createdAt)), badge);
  entry.append(summary, fieldList([
    ["ID брони", booking.id], ["Переговорная", booking.roomName], ["ID комнаты", booking.roomId],
    ["Начало", utcTime(booking.start)], ["Окончание", utcTime(booking.end)], ["ID слота", booking.slotId], ["ID сотрудника", booking.userId],
    ["Создана", utcTime(booking.createdAt)], ["Отметка присутствия", utcTime(booking.checkedInAt) || "Нет отметки"],
    ["ID серии", booking.seriesId], ["Запрошена конференция", booking.conferenceRequested ? "Да" : "Нет"],
    ["Конференция", conferenceLink(booking.conferenceLink)],
  ]));
  return entry;
}

function mountJournal(body, request) {
  body.innerHTML = `<div class="op-toolbar"><label>Броней на странице<select><option>10</option><option selected>20</option><option>50</option><option>100</option></select></label></div>
    <div class="op-results"></div><nav class="op-pages" aria-label="Страницы журнала"></nav>`;
  const size = body.querySelector("select");
  const results = body.querySelector(".op-results");
  const pages = body.querySelector("nav");
  let sequence = 0;
  async function load(page) {
    const version = ++sequence;
    results.replaceChildren(status("Загружаем брони…"));
    pages.replaceChildren();
    try {
      const { bookings, pagination } = await request(`/bookings/list?page=${page}&pageSize=${size.value}`);
      if (!body.isConnected || version !== sequence) return;
      const last = Math.max(1, Math.ceil(pagination.total / pagination.pageSize));
      if (page > last) return load(last);
      if (!bookings.length) {
        results.replaceChildren(status("Броней пока нет."));
        return;
      }
      results.replaceChildren(...bookings.map(bookingEntry));
      const back = action("Назад", () => load(page - 1));
      const next = action("Далее", () => load(page + 1));
      back.disabled = page <= 1;
      next.disabled = page >= last;
      pages.append(back, status(`Страница ${page} из ${last}. Всего броней: ${pagination.total}.`), next);
    } catch (error) {
      if (body.isConnected && version === sequence) failure(results, "Не удалось загрузить журнал броней.", () => load(page), error);
    }
  }
  size.addEventListener("change", () => load(1));
  load(1);
}

function reportTable(rows, names) {
  const wrapper = element("div", undefined, "op-table-scroll");
  wrapper.setAttribute("role", "region");
  wrapper.setAttribute("aria-label", "Суточные показатели по переговорным");
  wrapper.tabIndex = 0;
  const table = element("table");
  table.innerHTML = `<thead><tr><th scope="col">Переговорная</th><th scope="col">Всего броней</th><th scope="col">Активные</th><th scope="col">Отменённые</th><th scope="col">С отметкой присутствия</th><th scope="col">Начались без отметки</th></tr></thead><tbody></tbody>`;
  const tbody = table.tBodies[0];
  for (const room of rows) {
    const row = tbody.insertRow();
    const name = element("th", names.get(room.roomId) || room.roomId);
    name.scope = "row";
    row.append(name);
    for (const key of ["bookings", "active", "cancelled", "checkedIn", "unconfirmed"]) row.append(element("td", room[key]));
  }
  wrapper.append(table);
  return wrapper;
}

function mountReports(body, request) {
  body.innerHTML = `<div class="op-toolbar"><label>Дата отчёта, UTC<input type="date" required min="0001-01-01" max="9999-12-31"></label></div><div class="op-results"></div>`;
  const date = body.querySelector("input");
  const results = body.querySelector(".op-results");
  date.value = new Date().toISOString().slice(0, 10);
  let generation = 0;
  let names = new Map();
  let currentRows = null;
  function display() {
    results.replaceChildren(currentRows.length ? reportTable(currentRows, names) : status("На выбранную дату в отчёте нет броней."));
  }
  async function load() {
    const version = ++generation;
    currentRows = null;
    if (!date.validity.valid) {
      results.replaceChildren(status("Выберите дату отчёта."));
      return;
    }
    results.replaceChildren(status("Загружаем отчёт…"));
    try {
      const { rooms } = await request("/analytics/rooms/daily?date=" + date.value);
      if (!body.isConnected || version !== generation) return;
      currentRows = rooms;
      display();
    } catch (error) {
      if (body.isConnected && version === generation) failure(results, "Сервис аналитики временно недоступен.", load, error);
    }
  }
  request("/rooms/list").then(({ rooms }) => {
    names = new Map(rooms.map(room => [room.id, room.name]));
    if (body.isConnected && currentRows) display();
  }).catch(() => { /* The report also works with room IDs. */ });
  date.addEventListener("change", load);
  load();
}

const sections = {
  closures: ["Закрытия комнат", "Укажите, когда переговорная будет недоступна, и проверьте затронутые встречи."],
  journal: ["Журнал броней", "Откройте запись, чтобы посмотреть данные брони и сотрудника."],
  reports: ["Суточный отчёт", "Показатели сгруппированы по дате начала встречи в UTC и обновляются по мере обработки событий."],
};

export function mountOperations(container, { request, notify, initialView }) {
  const [title, description] = sections[initialView];
  const root = element("section", undefined, "workspace admin operations");
  const header = element("header", undefined, "workspace-heading");
  header.append(element("h1", title), element("p", description));
  const body = element("div", undefined, "op-body");
  root.append(header, body);
  container.replaceChildren(root);
  if (initialView === "journal") mountJournal(body, request);
  if (initialView === "reports") mountReports(body, request);
  if (initialView === "closures") mountClosures(body, request, notify);
  return () => root.remove();
}
