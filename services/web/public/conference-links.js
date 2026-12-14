import { conferenceURL, element } from "./booking-ui.js";

function showLink(host, value) {
  const url = conferenceURL(value);
  if (!url) {
    host.textContent = "Ссылка на видеовстречу недоступна.";
    return;
  }
  const link = element("a", "conference-link", "Открыть видеовстречу");
  link.href = url;
  link.target = "_blank";
  link.rel = "noopener noreferrer";
  host.replaceChildren(link);
}

export function watchConferenceLinks(readBookings, updateInactiveRow) {
  const pending = new Map();
  let timer;
  let controller;
  let delay = 1000;

  function pause() {
    clearTimeout(timer);
    timer = undefined;
    controller?.abort();
    controller = undefined;
  }

  function schedule(wait = delay) {
    if (pending.size && !document.hidden && !controller && timer === undefined) {
      timer = setTimeout(poll, wait);
    }
  }

  async function poll() {
    timer = undefined;
    if (document.hidden || !pending.size) return;
    const active = new AbortController();
    controller = active;
    try {
      const { bookings } = await readBookings(active.signal);
      if (active.signal.aborted) return;
      const latest = new Map(bookings.map(booking => [booking.id, booking]));
      for (const [id, host] of pending) {
        const booking = latest.get(id);
        if (!booking || booking.status !== "active") {
          if (!updateInactiveRow(id, booking)) continue;
        } else if (booking.conferenceLink) {
          showLink(host, booking.conferenceLink);
        } else {
          continue;
        }
        pending.delete(id);
      }
    } catch {
      // Keep the pending status when the network or provider is temporarily unavailable.
    } finally {
      if (controller === active) {
        controller = undefined;
        delay = Math.min(delay * 2, 15000);
        schedule();
      }
    }
  }

  function visibilityChanged() {
    if (document.hidden) pause();
    else schedule(0);
  }
  document.addEventListener("visibilitychange", visibilityChanged);

  function reset() {
    pause();
    pending.clear();
    delay = 1000;
  }
  return {
    append(summary, booking) {
      if (!booking.conferenceLink && !booking.conferenceRequested) return;
      const host = element("div", "conference-status");
      summary.append(host);
      if (booking.conferenceLink) {
        showLink(host, booking.conferenceLink);
      } else {
        host.setAttribute("role", "status");
        host.append(element("p", "booking-hint", "Готовится ссылка на видеовстречу."));
        pending.set(booking.id, host);
        schedule();
      }
    },
    reset,
    dispose() {
      document.removeEventListener("visibilitychange", visibilityChanged);
      reset();
    },
  };
}
