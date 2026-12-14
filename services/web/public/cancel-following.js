import { button, element, message } from "./booking-ui.js";

const plurals = new Intl.PluralRules("ru");
const meetings = { one: "встречу", few: "встречи", many: "встреч", other: "встречи" };

export function showFollowingCancellation(editor, path, { request, alive, notify, close, reload }) {
  const panel = element("div");
  const feedback = element("div");
  const actions = element("div", "booking-actions");
  const keep = button("Оставить брони", "secondary-button", close);
  const confirm = button("Подтвердить отмену", "secondary-button", submit);
  let bookingIds;
  actions.append(keep, confirm);
  panel.append(feedback, actions);
  editor.replaceChildren(panel);
  const current = () => alive() && editor.contains(panel);
  keep.focus();

  async function refreshPreview(changed = false) {
    bookingIds = null;
    confirm.disabled = true;
    feedback.replaceChildren(message("Проверяем встречи серии…"));
    try {
      const preview = await request(path);
      if (!current()) return;
      bookingIds = preview.bookingIds;
      const count = bookingIds.length;
      const question = "Отменить " + count + " " + meetings[plurals.select(count)] + " серии?";
      feedback.replaceChildren(message(changed ? "Список встреч изменился. " + question : question));
      confirm.disabled = !count;
    } catch (error) {
      if (!current()) return;
      if (error.status === 404 || error.status === 409) {
        notify("Эта отмена больше недоступна. Список броней обновлён.");
        await reload();
        return;
      }
      const repeat = button("Проверить ещё раз", "secondary-button", () => {
        keep.focus();
        refreshPreview(changed);
      });
      feedback.replaceChildren(message("Не удалось получить встречи серии.", true), repeat);
    }
  }

  async function submit() {
    if (confirm.disabled || !bookingIds?.length) return;
    keep.disabled = confirm.disabled = true;
    try {
      const { cancelledCount } = await request(path, { method: "POST", body: { bookingIds } });
      if (!current()) return;
      notify(cancelledCount ? "Выбранные встречи отменены." : "Выбранные встречи уже отменены.");
      await reload();
    } catch (error) {
      if (!current()) return;
      keep.disabled = false;
      if (error.code === "SERIES_CHANGED") {
        keep.focus();
        await refreshPreview(true);
      } else if (error.status === 404 || error.status === 409) {
        notify("Эта отмена больше недоступна. Список броней обновлён.");
        await reload();
      } else {
        notify("Не удалось подтвердить отмену. Повторите попытку.");
        confirm.disabled = false;
        confirm.focus();
      }
    }
  }
  refreshPreview();
}
