import { button, element, filterFields, formatMoment, initializeCriteria, readCriteria, status, timeFields } from "./availability-form.js";

export function mountSubscriptions(container, { request, notify, navigate, criteria }) {
  const root = element("div", "workspace");
  root.innerHTML = `
    <header class="workspace-heading"><h1>Подписки и уведомления</h1>
      <p>Укажите время встречи. Когда найдётся свободная комната, вы получите уведомление.</p></header>
    <div class="discovery-grid">
      <form class="criteria-panel">
        <h2 class="section-title">Новая подписка</h2>
        ${timeFields}${filterFields}
        <button type="submit" class="primary-button">Подписаться</button>
        <div class="submit-status"></div>
      </form>
      <div class="subscription-board">
        <div class="board-tools"><button type="button" class="secondary-button refresh-board">Обновить</button></div>
        <section class="discovery-results"><h2 class="section-title">Уведомления</h2><div class="notice-list"></div></section>
        <section class="discovery-results"><h2 class="section-title">Мои подписки</h2><div class="watch-list"></div></section>
      </div>
    </div>`;
  container.replaceChildren(root);
  const form = root.querySelector("form");
  const feedback = form.querySelector(".submit-status");
  const notices = root.querySelector(".notice-list");
  const watches = root.querySelector(".watch-list");
  const refresh = root.querySelector(".refresh-board");
  const controller = new AbortController();
  const options = { signal: controller.signal };
  let alive = true;
  let version = 0;
  let roomNames = new Map();
  initializeCriteria(form, criteria);

  function subscriptionRow(sub) {
    const row = element("article", "discovery-row");
    const text = element("div", "row-content");
    const parts = [sub.minCapacity != null ? "От " + sub.minCapacity + " мест" : "", sub.building, ...(sub.equipment || [])].filter(Boolean);
    const state = sub.notifiedAt ? "Уведомление отправлено" : Date.parse(sub.start) <= Date.now() ? "Время прошло" : "Ждём свободную комнату";
    text.append(element("h3", "room-name", formatMoment(sub.start)),
      element("p", "room-meta", parts.join(" · ") || "Любая переговорная"),
      element("span", "subscription-state", state));
    const remove = button("Отписаться", async () => {
      remove.disabled = true;
      try {
        await request("/subscriptions/" + encodeURIComponent(sub.id), { ...options, method: "DELETE" });
        if (!alive) return;
        notify("Подписка удалена.");
        await load();
        if (alive) refresh.focus();
      } catch {
        if (!alive) return;
        remove.disabled = false;
        feedback.replaceChildren(status("Не удалось подтвердить удаление. Обновите список и попробуйте ещё раз.", true));
      }
    });
    row.append(text, remove);
    return row;
  }

  function noticeRow(notice) {
    const row = element("article", "discovery-row");
    const text = element("div", "row-content");
    text.append(element("h3", "room-name", roomNames.get(notice.roomId) || "Переговорная"),
      element("p", "match-time", formatMoment(notice.start)),
      element("p", "room-meta", "Уведомление от " + formatMoment(notice.createdAt)));
    row.append(text);
    if (Date.parse(notice.start) > Date.now()) {
      row.append(button("Проверить время", () => navigate("rooms", { selection: {
        roomId: notice.roomId, slotId: notice.slotId, start: notice.start,
      } })));
    }
    return row;
  }

  async function load() {
    const current = ++version;
    refresh.disabled = true;
    const [watchResult, noticeResult, rooms] = await Promise.allSettled([
      request("/subscriptions", options), request("/notifications", options), request("/rooms/list", options),
    ]);
    if (!alive || current !== version) return;
    refresh.disabled = false;
    if (rooms.status === "fulfilled") roomNames = new Map(rooms.value.rooms.map(room => [room.id, room.name]));
    if (watchResult.status === "fulfilled") {
      const list = watchResult.value.subscriptions;
      watches.replaceChildren(...(list.length ? list.map(subscriptionRow) : [status("У вас пока нет подписок.")]));
    } else watches.replaceChildren(status("Не удалось загрузить подписки. Нажмите «Обновить».", true));
    if (noticeResult.status === "fulfilled") {
      const list = noticeResult.value.notifications;
      notices.replaceChildren(...(list.length ? list.map(noticeRow) : [status("Новых уведомлений пока нет.")]));
    } else notices.replaceChildren(status("Не удалось загрузить уведомления. Нажмите «Обновить».", true));
  }

  form.addEventListener("submit", async event => {
    event.preventDefault();
    const submit = form.querySelector('[type="submit"]');
    if (submit.disabled) return;
    const body = readCriteria(form);
    if (!body) return;
    submit.disabled = true;
    feedback.replaceChildren(status("Сохраняем подписку…"));
    try {
      const { subscription } = await request("/subscriptions", { ...options, method: "POST", body });
      if (!alive) return;
      feedback.replaceChildren(status(subscription.notifiedAt ? "Комната уже найдена. Откройте уведомление." : "Подписка сохранена."));
      await load();
    } catch {
      if (alive) feedback.replaceChildren(status("Не удалось подтвердить подписку. Повторите с теми же параметрами.", true));
    } finally { if (alive) submit.disabled = false; }
  });
  refresh.addEventListener("click", load);
  watches.append(status("Загружаем подписки…"));
  notices.append(status("Загружаем уведомления…"));
  load();
  return () => { alive = false; controller.abort(); };
}
