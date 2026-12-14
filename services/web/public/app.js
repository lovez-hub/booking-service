import { mountWorkspace } from "./workspace.js";
import { mountAdmin } from "./admin.js";
import { mountOperations } from "./admin-operations.js";
import { mountSearch } from "./room-search.js";
import { mountSubscriptions } from "./subscriptions.js";

const byId = id => document.getElementById(id);
const form = byId("auth-form");
const email = byId("email");
const password = byId("password");
const submit = form.querySelector('[type="submit"]');
const nav = byId("navigation");
const sectionNav = byId("section-nav");
const routes = new Map([...nav.querySelectorAll("a"), ...sectionNav.querySelectorAll("a")].map(link => [link.hash.slice(1), link]));
const screens = {
  rooms: mountWorkspace, search: mountSearch, bookings: mountWorkspace, subscriptions: mountSubscriptions,
  admin: mountAdmin, closures: mountOperations, journal: mountOperations, reports: mountOperations,
};
const host = byId("workspace-host");
const sessionKey = "prosvet.session";
let session = restoreSession();
let disposeWorkspace;
let notifyTimer;
let authVersion = 0;
let returnView = "";
let nextScreen;

function tokenInfo(token) {
  const part = token.split(".")[1].replace(/-/g, "+").replace(/_/g, "/");
  const { role, exp } = JSON.parse(atob(part));
  if (!["user", "admin"].includes(role) || !Number.isFinite(exp) || exp <= Date.now() / 1000) {
    throw new Error("Срок действия сессии истёк.");
  }
  return { token, role };
}

function restoreSession() {
  try {
    const token = sessionStorage.getItem(sessionKey);
    return token ? tokenInfo(token) : null;
  } catch {
    return null;
  }
}

function notify(message) {
  clearTimeout(notifyTimer);
  const notice = byId("notice");
  notice.textContent = message;
  notifyTimer = setTimeout(() => { notice.textContent = ""; }, 6000);
}

function logout(message, afterLogin = "") {
  session = null;
  returnView = afterLogin;
  nextScreen = null;
  try { sessionStorage.removeItem(sessionKey); } catch { /* Storage is optional. */ }
  form.reset();
  replaceView("login");
  notify(message);
}

async function request(path, { method = "GET", headers = {}, body, signal } = {}) {
  const signedIn = session;
  const outgoing = new Headers(headers);
  if (body !== undefined) outgoing.set("Content-Type", "application/json");
  if (signedIn) outgoing.set("Authorization", "Bearer " + signedIn.token);
  const response = await fetch("/api" + path, {
    method, headers: outgoing, body: body === undefined ? undefined : JSON.stringify(body),
    signal, cache: "no-store",
  });
  const type = response.headers.get("content-type") || "";
  const result = type.includes("application/json") ? await response.json() : await response.text();
  if (!response.ok) {
    if (response.status === 401 && signedIn && signedIn === session) logout("Сессия истекла. Войдите снова.", location.hash.slice(1));
    const error = new Error(result?.error?.message || "Не удалось выполнить запрос.");
    error.status = response.status;
    error.code = result?.error?.code;
    if (error.code === "SLOT_ALREADY_BOOKED") {
      const link = response.headers.get("Link") || "";
      const alternate = /^<(\/rooms\/alternatives\?[^<>#]+)>;\s*rel="alternate"$/.exec(link);
      if (alternate) error.alternativePath = alternate[1];
    }
    throw error;
  }
  return result;
}

function navigate(view, options = {}) {
  nextScreen = { view, options };
  if (location.hash === "#" + view) render(false);
  else location.hash = view;
}

function replaceView(view) {
  history.replaceState(null, "", "#" + view);
  render(true);
}

function showPassword(show) {
  password.type = show ? "text" : "password";
  byId("reveal").setAttribute("aria-pressed", String(show));
  byId("reveal").querySelector("use").setAttribute("href", "/icons.svg#" + (show ? "eye-off" : "eye"));
}

function render(focus) {
  authVersion++;
  if (disposeWorkspace) disposeWorkspace();
  disposeWorkspace = null;
  host.replaceChildren();
  const fragment = location.hash.slice(1);
  const bookingLink = /^bookings\/([0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12})$/i.exec(fragment);
  const view = bookingLink ? "bookings" : fragment;
  const active = Boolean(session);
  const isAdmin = session?.role === "admin";
  byId("entry").hidden = active;
  host.hidden = !active;
  nav.hidden = !active;
  sectionNav.hidden = true;
  byId("logout").hidden = !active;
  document.body.classList.toggle("signed-in", active);
  byId("employee-guide").hidden = isAdmin;
  byId("admin-guide").hidden = !isAdmin;
  byId("help-title").textContent = isAdmin ? "Управление переговорными" : "Как забронировать переговорную";

  if (active) {
    const navLinks = nav.querySelectorAll("a");
    for (const link of navLinks) {
      link.hidden = Boolean(link.dataset.role && link.dataset.role !== session.role);
    }
    const section = routes.get(view)?.dataset.section || view;
    const activeLink = [...navLinks].find(link => !link.hidden && link.hash === "#" + section)
      || nav.querySelector(isAdmin ? '[href="#admin"]' : '[href="#rooms"]');
    const group = activeLink.hash.slice(1);
    const signedInView = group === section ? view : group;
    if (view !== signedInView) history.replaceState(null, "", "#" + signedInView);
    for (const link of navLinks) {
      if (link === activeLink) link.setAttribute("aria-current", "page");
      else link.removeAttribute("aria-current");
    }
    for (const link of sectionNav.querySelectorAll("a")) {
      link.hidden = link.dataset.section !== group;
      if (!link.hidden) sectionNav.hidden = false;
      if (link.hash === "#" + signedInView) link.setAttribute("aria-current", "page");
      else link.removeAttribute("aria-current");
    }
    const options = nextScreen?.view === signedInView ? nextScreen.options : {};
    nextScreen = null;
    disposeWorkspace = screens[signedInView](host, { ...options, request, notify, navigate, role: session.role,
      initialView: signedInView, bookingId: bookingLink?.[1].toLowerCase() });
    document.title = (host.querySelector("h1")?.textContent || activeLink.textContent) + " — Просвет";
  } else {
    if (routes.has(view)) returnView = fragment;
    const register = view === "register";
    byId("entry-title").textContent = register ? "Создать аккаунт" : "Вход в аккаунт";
    byId("entry-description").textContent = register
      ? "Укажите рабочую почту и придумайте пароль для бронирования переговорных."
      : "Войдите с рабочей почтой, чтобы выбрать комнату и время встречи.";
    password.value = "";
    password.autocomplete = register ? "new-password" : "current-password";
    password.placeholder = register ? "Придумайте пароль" : "Введите пароль";
    showPassword(false);
    byId("submit-label").textContent = register ? "Создать аккаунт" : "Войти";
    submit.disabled = false;
    byId("auth-error").textContent = "";
    byId("switch-prompt").textContent = register ? "Уже есть аккаунт?" : "Нет аккаунта?";
    const switchLink = byId("switch-link");
    switchLink.textContent = register ? "Войти" : "Зарегистрироваться";
    switchLink.href = register ? "#login" : "#register";
    document.title = byId("entry-title").textContent + " — Просвет";
  }
  if (focus) {
    const title = byId("main").querySelector(active ? "#workspace-host h1" : "#entry-title");
    if (title) {
      title.tabIndex = -1;
      title.focus({ preventScroll: true });
    }
  }
}

function authMessage(error, register) {
  if (!error.status || error.status >= 500) return "Не удалось связаться с сервисом. Проверьте соединение и попробуйте ещё раз.";
  if (error.status === 401) return "Почта или пароль не подошли. Проверьте их и попробуйте ещё раз.";
  if (register && error.message.includes("already registered")) return "Эта почта уже зарегистрирована. Перейдите ко входу в аккаунт.";
  return "Проверьте адрес почты и пароль, затем попробуйте ещё раз.";
}

form.addEventListener("submit", async event => {
  event.preventDefault();
  if (submit.disabled) return;
  const version = authVersion;
  const register = location.hash === "#register";
  const credentials = { email: email.value.trim(), password: password.value };
  const errorBox = byId("auth-error");
  errorBox.textContent = "";
  if (register && new TextEncoder().encode(credentials.password).length > 72) {
    errorBox.textContent = "Пароль слишком длинный. Используйте до 72 байт (72 латинские буквы или 36 кириллических).";
    password.focus();
    return;
  }
  submit.disabled = true;
  byId("submit-label").textContent = register ? "Создаём аккаунт…" : "Входим…";
  let registered = false;
  try {
    if (register) {
      await request("/register", { method: "POST", body: { ...credentials, role: "user" } });
      registered = true;
      if (version !== authVersion) return;
    }
    const result = await request("/login", { method: "POST", body: credentials });
    if (version !== authVersion) return;
    session = tokenInfo(result.token);
    try { sessionStorage.setItem(sessionKey, result.token); } catch { /* Keep this page signed in. */ }
    form.reset();
    replaceView(returnView || (session.role === "admin" ? "admin" : "rooms"));
    if (registered) notify("Аккаунт создан.");
  } catch (error) {
    if (version !== authVersion) return;
    if (registered) {
      replaceView("login");
      errorBox.textContent = "Аккаунт создан. Введите пароль, чтобы войти.";
      password.focus();
    } else {
      errorBox.textContent = authMessage(error, register);
    }
  } finally {
    if (version === authVersion) {
      submit.disabled = false;
      byId("submit-label").textContent = register ? "Создать аккаунт" : "Войти";
    }
  }
});

byId("reveal").addEventListener("click", () => showPassword(password.type === "password"));
byId("logout").addEventListener("click", () => logout("Вы вышли из аккаунта."));
byId("help-open").addEventListener("click", () => byId("help").showModal());
document.querySelector(".skip").addEventListener("click", event => {
  event.preventDefault();
  byId("main").focus();
});
window.addEventListener("hashchange", () => render(true));

const localClock = new Intl.DateTimeFormat("ru-RU", { hour: "2-digit", minute: "2-digit" });
const currentDate = new Intl.DateTimeFormat("ru-RU", { weekday: "short", day: "numeric", month: "long" });
function updateClock() {
  const now = new Date();
  const date = currentDate.format(now);
  byId("today").textContent = date.charAt(0).toUpperCase() + date.slice(1);
  byId("today").dateTime = now.toISOString();
  byId("local-time").textContent = localClock.format(now);
}

async function checkConnection() {
  let online = false;
  try {
    const result = await fetch("/api/_info", { cache: "no-store", signal: AbortSignal.timeout(6000) });
    online = result.ok;
  } catch { /* The status text also covers a failed connection. */ }
  const status = byId("availability");
  status.dataset.online = String(online);
  status.lastElementChild.textContent = online ? "Сервис доступен" : "Нет связи с сервисом";
}

render(false);
updateClock();
checkConnection();
setInterval(updateClock, 10000);
window.addEventListener("online", checkConnection);
document.addEventListener("visibilitychange", () => { if (!document.hidden) checkConnection(); });
