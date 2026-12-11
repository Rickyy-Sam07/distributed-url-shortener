"use strict";

const byID = id => document.getElementById(id);
const connectPanel = byID("connect-panel");
const dashboard = byID("dashboard");
const connectButton = byID("connect-button");
const keyInput = byID("api-key");
const refreshButton = byID("refresh");
const createButton = byID("create-button");
const destination = byID("destination");
const shortURL = byID("short-url");
const result = byID("result");
const rows = byID("links");
const date = new Intl.DateTimeFormat(undefined, { month: "short", day: "numeric", year: "numeric" });
const clock = new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit", second: "2-digit" });
const numbers = new Intl.NumberFormat();
let session = null;

function feedback(id, message = "", isError = false) {
  const element = byID(id);
  element.textContent = message;
  element.hidden = !message;
  element.classList.toggle("error", isError);
}

function connection(label, state) {
  const element = byID("connection");
  element.textContent = label;
  element.dataset.state = state;
}

function disconnect(message = "") {
  session?.refresh?.abort();
  session = null;
  dashboard.hidden = true;
  connectPanel.hidden = false;
  byID("disconnect").hidden = true;
  byID("shards").replaceChildren();
  rows.replaceChildren();
  result.hidden = true;
  shortURL.value = "";
  destination.value = "";
  keyInput.value = "";
  refreshButton.disabled = false;
  createButton.disabled = false;
  feedback("connect-feedback", message, true);
  feedback("create-feedback");
  feedback("copy-feedback");
  feedback("dashboard-feedback");
  connection("Disconnected", "off");
  keyInput.focus();
}

async function request(active, path, { method = "GET", body, signal } = {}) {
  const headers = { Authorization: "Bearer " + active.key };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  const response = await fetch(path, { method, headers, body: JSON.stringify(body), signal });
  const value = await response.json().catch(() => ({}));
  if (!response.ok) {
    const error = new Error(value.error || "The request failed. Try again.");
    error.status = response.status;
    throw error;
  }
  return value;
}

function linkURL(code) {
  return new URL("/r/" + encodeURIComponent(code), window.location.origin).href;
}

async function copyLink(url, feedbackID, field) {
  try {
    await navigator.clipboard.writeText(url);
    feedback(feedbackID, "Short link copied.");
  } catch {
    if (field) {
      field.focus();
      field.select();
    }
    feedback(feedbackID, "Copy the short link from its address.", true);
  }
}

function render(active, data) {
  byID("total-links").textContent = numbers.format(data.total);
  byID("last-backend").textContent = data.backend;
  const meters = document.createDocumentFragment();
  for (const shard of data.shards) {
    const node = byID("shard-template").content.cloneNode(true);
    const name = "Shard " + shard.id;
    node.querySelector("span").textContent = name;
    node.querySelector("strong").textContent = numbers.format(shard.count);
    const meter = node.querySelector("meter");
    meter.max = Math.max(1, data.total);
    meter.value = shard.count;
    meter.setAttribute("aria-label", name + " link count");
    meters.append(node);
  }
  byID("shards").replaceChildren(meters);

  const signature = data.links.map(link => link.code).join(",");
  if (active.signature !== signature) {
    const items = document.createDocumentFragment();
    for (const link of data.links) {
      const item = byID("link-template").content.cloneNode(true);
      const anchor = item.querySelector("a");
      anchor.href = linkURL(link.code);
      anchor.textContent = link.path;
      item.querySelector(".destination-cell").textContent = link.destination;
      item.querySelector(".shard-label").textContent = String(link.shard);
      item.querySelector("time").dateTime = link.created_at;
      item.querySelector("time").textContent = date.format(new Date(link.created_at));
      const copy = item.querySelector(".copy");
      copy.setAttribute("aria-label", "Copy link " + link.code);
      copy.addEventListener("click", () => void copyLink(anchor.href, "copy-feedback"));
      items.append(item);
    }
    rows.replaceChildren(items);
    active.signature = signature;
  }
  byID("empty").hidden = data.links.length > 0;
  byID("table-wrap").hidden = data.links.length === 0;
  byID("sync-time").textContent = "Synced at " + clock.format(new Date());
}

async function refresh({ initial = false, force = false } = {}) {
  const active = session;
  if (!active || (active.refresh && !force)) return false;
  active.refresh?.abort();
  const controller = new AbortController();
  active.refresh = controller;
  refreshButton.disabled = true;
  try {
    const data = await request(active, "/api/overview", { signal: controller.signal });
    if (session !== active || controller.signal.aborted) return false;
    render(active, data);
    feedback("dashboard-feedback");
    connection("Live", "live");
    return true;
  } catch (error) {
    if (session !== active || controller.signal.aborted) return false;
    if (error.status === 401) {
      disconnect("That API key was rejected.");
    } else {
      feedback(initial ? "connect-feedback" : "dashboard-feedback", error.message, true);
      connection(initial ? "Disconnected" : "Sync interrupted", initial ? "off" : "stale");
    }
    return false;
  } finally {
    if (session === active && active.refresh === controller) {
      active.refresh = null;
      refreshButton.disabled = false;
    }
  }
}

byID("connect-form").addEventListener("submit", async event => {
  event.preventDefault();
  if (connectButton.disabled) return;
  const key = keyInput.value.trim();
  if (!key) {
    feedback("connect-feedback", "Enter your API key.", true);
    return;
  }
  connectButton.disabled = true;
  connectButton.textContent = "Connecting…";
  feedback("connect-feedback");
  connection("Connecting", "off");
  session = { key, refresh: null, signature: null };
  const connected = await refresh({ initial: true });
  keyInput.value = "";
  if (connected) {
    connectPanel.hidden = true;
    dashboard.hidden = false;
    byID("disconnect").hidden = false;
    destination.focus();
  } else {
    session = null;
    keyInput.focus();
  }
  connectButton.disabled = false;
  connectButton.textContent = "Connect";
});

byID("create-form").addEventListener("submit", async event => {
  event.preventDefault();
  const active = session;
  if (!active || createButton.disabled) return;
  createButton.disabled = true;
  feedback("create-feedback");
  result.hidden = true;
  try {
    const link = await request(active, "/api/links", { method: "POST", body: { url: destination.value.trim() } });
    if (session !== active) return;
    shortURL.value = linkURL(link.code);
    result.hidden = false;
    destination.value = "";
    feedback("create-feedback", "Short link created.");
    await refresh({ force: true });
  } catch (error) {
    if (session !== active) return;
    if (error.status === 401) disconnect("Your API key was rejected. Enter it again to reconnect.");
    else feedback("create-feedback", error.message, true);
  } finally {
    if (session === active) createButton.disabled = false;
  }
});

byID("copy-result").addEventListener("click", () => void copyLink(shortURL.value, "create-feedback", shortURL));
byID("disconnect").addEventListener("click", () => disconnect());
refreshButton.addEventListener("click", () => void refresh());
setInterval(() => {
  if (session && !dashboard.hidden && !document.hidden) void refresh();
}, 15000);
