import { button, criteriaQuery, element, filterFields, formatMoment, initializeCriteria, readCriteria, readEnd, status, timeFields } from "./availability-form.js";
import { meetingTime } from "./booking-time.js";

export function mountSearch(container, { request, role, navigate }) {
  const root = element("div", "workspace");
  root.innerHTML = `
    <header class="workspace-heading"><h1>Поиск переговорной</h1>
      <p>Найдите свободное время сразу во всех подходящих комнатах.</p></header>
    <div class="discovery-grid">
      <form class="criteria-panel">
        <label>Когда искать<select name="mode">
          <option value="exact">К точному времени</option>
          <option value="range">В интервале до семи суток</option>
          <option value="catalog">Без привязки ко времени</option>
        </select></label>
        <fieldset class="criteria-times">${timeFields}
          <label class="range-only" hidden>Окончание<input name="end" type="datetime-local"></label>
          <label class="range-only" hidden>Количество вариантов<input name="limit" type="number" min="1" max="10" value="10" step="1"></label>
        </fieldset>
        ${filterFields}
        <button class="primary-button" type="submit">Найти переговорную</button>
      </form>
      <section class="discovery-results" aria-label="Результаты поиска"></section>
    </div>`;
  container.replaceChildren(root);
  const form = root.querySelector("form");
  const results = root.querySelector(".discovery-results");
  const { mode, limit } = form.elements;
  initializeCriteria(form);
  let generation = 0;
  let controller;

  function resetResults() {
    generation++;
    controller?.abort();
    results.replaceChildren(element("h2", "section-title", "Результаты поиска"),
      status("Выберите параметры и нажмите «Найти переговорную»."));
  }
  function changeMode() {
    const range = mode.value === "range";
    const times = form.querySelector(".criteria-times");
    times.hidden = times.disabled = mode.value === "catalog";
    for (const label of form.querySelectorAll(".range-only")) {
      label.hidden = !range;
      const input = label.querySelector("input");
      input.disabled = !range;
      input.required = range;
    }
  }

  function resultRow({ room, slot }) {
    const article = element("article", "discovery-row");
    const text = element("div", "row-content");
    text.append(element("h3", "room-name", room.name));
    if (slot) text.append(element("p", "match-time", meetingTime(slot.start, slot.end)));
    const meta = [room.building, room.capacity != null ? "Мест: " + room.capacity : "", ...(room.equipment || [])].filter(Boolean);
    if (meta.length) text.append(element("p", "room-meta", meta.join(" · ")));
    const choose = button(slot && role === "user" ? "Выбрать время" : "Открыть комнату", () =>
      navigate("rooms", { selection: { roomId: room.id, slotId: slot?.id, start: slot?.start } }));
    article.append(text, choose);
    return article;
  }

  async function search() {
    const kind = mode.value;
    const criteria = readCriteria(form, kind !== "catalog");
    if (!criteria) return;
    if (kind === "range") {
      criteria.end = readEnd(form, criteria.start);
      if (!criteria.end) return;
      criteria.limit = limit.valueAsNumber;
    }
    const version = ++generation;
    controller?.abort();
    controller = new AbortController();
    results.replaceChildren(status("Ищем подходящие переговорные…"));
    const route = { exact: "search", range: "alternatives", catalog: "list" }[kind];
    try {
      const data = await request("/rooms/" + route + "?" + criteriaQuery(criteria), { signal: controller.signal });
      if (generation !== version) return;
      const rows = kind === "catalog" ? data.rooms.map(room => ({ room })) : data.matches;
      const heading = element("h2", "section-title", kind === "catalog" ? "Подходящие комнаты" : "Свободные интервалы");
      results.replaceChildren(heading);
      if (criteria.start) {
        const description = formatMoment(criteria.start) + (criteria.end ? " — " + formatMoment(criteria.end) : "");
        results.append(element("p", "section-description", description));
      }
      if (!rows.length) {
        results.append(status("По этим параметрам ничего не найдено. Измените время или требования к комнате."));
      } else {
        results.append(...rows.map(resultRow));
      }
      if (kind === "exact" && role === "user") {
        results.append(button("Подписаться на это время", () => navigate("subscriptions", { criteria })));
      }
    } catch (error) {
      if (generation !== version) return;
      const label = error.status === 400 ? "Проверьте время и параметры поиска." : "Не удалось выполнить поиск.";
      results.replaceChildren(status(label, true), button("Повторить поиск", search));
    }
  }

  form.addEventListener("input", resetResults);
  mode.addEventListener("change", changeMode);
  form.addEventListener("submit", event => { event.preventDefault(); search(); });
  changeMode();
  resetResults();
  return () => { generation++; controller?.abort(); };
}
