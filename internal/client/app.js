const api = "/api/v1";
const state = {
  roles: ["user"], board: null, cards: [], messages: [], folder: { type: "role", key: "user" },
  message: "", card: "", jobs: [], job: "", events: null, output: "", schedule: null,
};
const labels = { todo: "To do", in_progress: "In progress", qa: "QA", pr: "PR" };
const $ = (id) => document.getElementById(id);
const label = (text) => labels[text] ?? (text ? text[0].toUpperCase() + text.slice(1).replaceAll("_", " ") : "");
const path = (value) => encodeURIComponent(value);
const date = (value) => value ? new Date(value).toLocaleString(undefined, { dateStyle: "medium", timeStyle: "short" }) : "";

function node(tag, text, className) {
  const el = document.createElement(tag);
  if (text !== undefined) el.textContent = text;
  if (className) el.className = className;
  return el;
}

function button(text, fn) {
  const el = node("button", text);
  el.type = "button";
  el.addEventListener("click", () => perform(fn));
  return el;
}

async function request(url, { method = "GET", body, role } = {}) {
  const headers = {};
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (role) headers["X-DevShop-Role"] = role;
  const response = await fetch(api + url, {
    method, headers, body: body === undefined ? undefined : JSON.stringify(body),
  });
  const result = (response.headers.get("Content-Type") ?? "").includes("application/json")
    ? await response.json() : await response.text();
  if (!response.ok) {
    const err = new Error(result?.error || (typeof result === "string" && result.trim()) || `Request failed (${response.status})`);
    err.status = response.status;
    throw err;
  }
  return result;
}

function notify(text, isError = false) {
  const target = document.querySelector("dialog[open]");
  const notice = target?.querySelector(".notice") ?? (target ? node("p", "", "notice") : $("notice"));
  if (target && !notice.isConnected) target.prepend(notice);
  notice.classList.toggle("error", isError);
  notice.textContent = text;
  notice.hidden = !text;
  if (target) notice.setAttribute("role", "alert");
}

async function perform(fn) {
  try {
    await fn();
  } catch (err) {
    notify(err.message, true);
  }
}

function view() {
  return location.hash === "#inbox" ? "inbox" : "board";
}

function showView() {
  const inbox = view() === "inbox";
  $("board-view").hidden = inbox;
  $("board-actions").hidden = inbox;
  $("inbox-view").hidden = !inbox;
  $("compose").hidden = !inbox;
  $("view-title").textContent = inbox ? "Sprint inbox" : "Sprint board";
  for (const name of ["board", "inbox"]) {
    if (name === view()) $("nav-" + name).setAttribute("aria-current", "page");
    else $("nav-" + name).removeAttribute("aria-current");
  }
  if (inbox) renderInbox();
}

let revision = 0;
let refreshTimer;
async function refresh() {
  const rev = ++revision;
  const [info, board] = await Promise.all([
    request("/"), request("/status").catch((err) => {
      if (err.status === 404) return null;
      throw err;
    }),
  ]);
  const messages = board ? await request("/mail?all=true") : [];
  if (revision !== rev) return;
  state.roles = info.roles;
  if (state.board?.sprint.id !== board?.sprint.id) {
    state.card = "";
    state.message = "";
    $("card-dialog").close();
  }
  state.board = board;
  state.cards = board?.cards ?? [];
  state.messages = messages;
  $("setup").hidden = Boolean(board);
  $("workspace").hidden = !board;
  $("unread").hidden = !(board?.unread > 0);
  $("unread").textContent = board?.unread ?? "";
  if (!board) return;
  $("sprint-context").textContent = `${board.sprint.id} · ${board.sprint.repo_dir} · ${board.sprint.base_branch}`;
  $("goal").textContent = board.sprint.goal || board.sprint.prompt;
  renderBoard();
  showView();
  if ($("card-dialog").open && state.card) {
    const card = state.cards.find((item) => item.id === state.card);
    if (card) await showCard(card, false);
    else $("card-dialog").close();
  }
}

function queueRefresh() {
  clearTimeout(refreshTimer);
  refreshTimer = setTimeout(() => perform(refresh), 140);
}

function allowed(card, status) {
  return (state.board.moves[card.status] ?? []).includes(status);
}

async function move(card, status) {
  if (status === card.status) return;
  await request(`/cards/${path(card.id)}/move`, { method: "POST", body: { status } });
  notify(`${card.id} moved to ${label(status)}.`);
  await refresh();
}

let dragging = "";
function renderBoard() {
  const board = $("board");
  const scroll = board.scrollLeft;
  const focused = board.contains(document.activeElement) && document.activeElement.dataset.card;
  const columns = [];
  for (const status of state.board.columns) {
    const cards = state.cards.filter((card) => card.status === status);
    if (!cards.length && ["blocked", "split"].includes(status)) continue;
    const col = node("section", undefined, "column status-" + status);
    col.setAttribute("aria-label", label(status));
    const heading = node("h2");
    heading.append(node("span", "", "dot"), document.createTextNode(label(status)), node("span", cards.length, "count"));
    col.append(heading);
    col.addEventListener("dragover", (event) => {
      const card = state.cards.find((item) => item.id === dragging);
      if (card && allowed(card, status)) {
        event.preventDefault();
        event.dataTransfer.dropEffect = "move";
        col.classList.add("drop-target");
      }
    });
    col.addEventListener("dragleave", (event) => {
      if (!col.contains(event.relatedTarget)) col.classList.remove("drop-target");
    });
    col.addEventListener("drop", (event) => {
      event.preventDefault();
      col.classList.remove("drop-target");
      const card = state.cards.find((item) => item.id === event.dataTransfer.getData("text/plain"));
      if (card && allowed(card, status)) perform(() => move(card, status));
    });
    for (const card of cards) {
      const item = button("", () => showCard(card));
      item.className = "ticket";
      item.dataset.card = card.id;
      item.draggable = true;
      item.addEventListener("dragstart", (event) => {
        dragging = card.id;
        event.dataTransfer.setData("text/plain", card.id);
        event.dataTransfer.effectAllowed = "move";
      });
      item.addEventListener("dragend", () => {
        dragging = "";
        board.querySelectorAll(".drop-target").forEach((item) => item.classList.remove("drop-target"));
      });
      const meta = node("span", undefined, "ticket-meta");
      meta.append(node("span", card.id), node("span", "P" + card.priority));
      item.append(meta, node("span", card.title, "ticket-title"));
      if (card.labels?.length) {
        const tags = node("span");
        tags.append(...card.labels.map((value) => node("span", value, "tag")));
        item.append(tags);
      }
      const footer = node("span", card.assignee || "Unassigned", "ticket-footer");
      if (card.review_failures) footer.append(node("span", ` · ${card.review_failures} failed checks`, "failure"));
      item.append(footer);
      col.append(item);
    }
    columns.push(col);
  }
  board.replaceChildren(...columns);
  board.scrollLeft = scroll;
  if (focused) [...board.querySelectorAll(".ticket")].find((item) => item.dataset.card === focused)?.focus({ preventScroll: true });
}

function options(select, values, selected) {
  select.replaceChildren(...values.map(([value, text]) => {
    const option = node("option", text);
    option.value = value;
    return option;
  }));
  if (values.some(([value]) => value === selected)) select.value = selected;
  return select;
}

function selectField(title, values, selected) {
  const field = node("label", title);
  const select = options(node("select"), values, selected);
  select.setAttribute("aria-label", title);
  field.append(select);
  return [field, select];
}

async function showCard(card, open = true) {
  state.card = card.id;
  const content = $("card-content");
  const previous = content.dataset.loaded;
  const patchWasOpen = content.querySelector("details")?.open ?? false;
  $("card-title").textContent = card.title;
  $("card-id").textContent = `${card.id} · ${label(card.status)} · ${card.assignee || "Unassigned"}`;
  const controls = node("div", undefined, "card-controls");
  const [priority, prioritySelect] = selectField("Priority", [1, 2, 3, 4, 5].map((n) => [String(n), "P" + n]), String(card.priority));
  prioritySelect.addEventListener("change", () => perform(async () => {
    await request("/cards/" + path(card.id), { method: "PATCH", body: { priority: Number(prioritySelect.value) } });
    await refresh();
  }));
  controls.append(priority);
  const moves = state.board.moves[card.status] ?? [];
  if (moves.length) {
    const [field, select] = selectField("Move to", [["", "Choose a column"], ...moves.map((status) => [status, label(status)])], "");
    select.addEventListener("change", () => select.value && perform(() => move(card, select.value)));
    controls.append(field);
  }
  if (card.status === "pr") {
    controls.append(button("Merge PR", async () => {
      if (!confirm(`Merge ${card.id} into ${state.board.sprint.base_branch}?`)) return;
      await request(`/cards/${path(card.id)}/merge`, { method: "POST" });
      await refresh();
    }));
  }
  const eligible = { in_progress: [card.assignee], review: card.reviewers, qa: ["qa"] }[card.status]?.filter((role) => state.roles.includes(role));
  if (eligible?.length) {
    const [field, select] = selectField("Agent", eligible.map((role) => [role, role]), eligible[0]);
    controls.append(field, button("Run turn", async () => {
      await startJob({ action: "turn", role: select.value, card: card.id });
      $("card-dialog").close();
    }));
  }
  controls.append(button("Card mail", () => {
    state.folder = { type: "thread", key: card.id };
    state.message = "";
    $("card-dialog").close();
    location.hash = "inbox";
    showView();
  }));
  const details = [controls];
  if (card.description) details.push(node("p", card.description, "preserve"));
  if (card.acceptance?.length) {
    const list = node("ul");
    list.append(...card.acceptance.map((item) => node("li", item)));
    details.push(node("h3", "Acceptance"), list);
  }
  if (card.history?.length) {
    const history = node("ol", undefined, "card-history");
    for (const item of [...card.history].reverse()) {
      const li = node("li");
      li.append(node("strong", `${item.by} · ${item.event.replaceAll("_", " ")}`), node("p", date(item.at), "muted"));
      if (item.note) li.append(node("p", item.note, "preserve"));
      history.append(li);
    }
    details.push(node("h3", "History"), history);
  }
  const patch = node("details");
  patch.open = previous === card.id && patchWasOpen;
  const pre = node("pre", "Loading patch…", "patch");
  pre.tabIndex = 0;
  patch.append(node("summary", "Patch"), pre);
  details.push(patch);
  content.replaceChildren(...details);
  content.dataset.loaded = card.id;
  if (open && !$("card-dialog").open) $("card-dialog").showModal();
  const patchURL = ["pr", "done", "split"].includes(card.status) ? `/prs/${path(card.id)}/patch` : "";
  try {
    let diff;
    if (patchURL) diff = await request(patchURL).catch((err) => {
      if (err.status !== 404) throw err;
      return "";
    });
    diff ||= await request(`/cards/${path(card.id)}/diff`);
    pre.textContent = diff || "No committed changes to display.";
  } catch (err) {
    pre.textContent = err.message;
  }
}

function inInbox(msg, role) {
  const recipients = [...msg.to, ...(msg.cc ?? [])];
  return recipients.includes(role) || (msg.from !== role && recipients.includes("team"));
}

function renderInbox() {
  const folders = $("folders");
  const data = [["all", "", "All mail"], ...state.roles.map((role) => ["role", role, role]),
    ...state.cards.map((card) => ["thread", card.id, card.id + " " + card.title])];
  const links = [];
  let last = "all";
  for (const [type, key, text] of data) {
    if (type !== last) links.push(node("h2", type === "role" ? "By role" : "By card"));
    last = type;
    const el = button(text, () => { state.folder = { type, key }; state.message = ""; renderInbox(); });
    if (type === state.folder.type && key === state.folder.key) {
      el.setAttribute("aria-current", "page");
      $("folder-title").textContent = text;
    }
    links.push(el);
  }
  folders.replaceChildren(...links);
  const { type, key } = state.folder;
  const role = type === "role" ? key : "user";
  const list = [...state.messages].reverse().filter((msg) => type === "all" ||
    (type === "thread" && msg.thread === key) || (type === "role" && inInbox(msg, key)));
  const reading = $("message");
  const rows = list.map((msg) => {
    const li = node("li");
    const el = button("", async () => {
      state.message = msg.id;
      renderInbox();
      if (inInbox(msg, role) && !msg.read_by?.includes(role)) {
        await request(`/mail/${path(msg.id)}/read`, { method: "POST", role });
        await refresh();
      }
    });
    if (msg.id === state.message) el.setAttribute("aria-current", "true");
    if (inInbox(msg, role) && !msg.read_by?.includes(role)) el.className = "unread";
    el.append(node("span", `${msg.from} · ${date(msg.at)}`, "message-meta"), node("span", msg.subject, "mail-subject"));
    if (msg.thread) el.append(node("span", msg.thread, "message-meta"));
    li.append(el);
    return li;
  });
  $("messages").replaceChildren(...(rows.length ? rows : [node("li", "No messages in this folder.", "empty")]));
  const selected = list.find((msg) => msg.id === state.message);
  if (!selected) {
    reading.replaceChildren(node("p", "Select a message to read it.", "empty"));
    return;
  }
  reading.replaceChildren(node("h2", selected.subject),
    node("p", `${selected.from} → ${selected.to.join(", ")}` + (selected.cc?.length ? ` · Cc ${selected.cc.join(", ")}` : "")),
    node("p", [date(selected.at), selected.thread].filter(Boolean).join(" · "), "muted"),
    node("p", selected.body, "message-body"),
    button("Reply", () => openCompose(selected)));
}

function openCompose(reply) {
  const form = $("compose-form");
  form.reset();
  const { type, key } = state.folder;
  options(form.elements.from, state.roles.map((role) => [role, role]), type === "role" ? key : "user");
  const thread = reply?.thread ?? (type === "thread" ? key : "");
  const threads = [["", "General mail"], ...state.cards.map((card) => [card.id, card.id + " " + card.title])];
  if (thread && !threads.some(([value]) => value === thread)) threads.push([thread, thread]);
  options(form.elements.thread, threads, thread);
  $("mail-roles").replaceChildren(...["team", ...state.roles].map((role) => {
    const option = node("option");
    option.value = role;
    return option;
  }));
  if (reply) {
    form.elements.to.value = reply.from;
    form.elements.subject.value = reply.subject.startsWith("Re: ") ? reply.subject : "Re: " + reply.subject;
  }
  $("compose-dialog").showModal();
}

function handleForm(id, fn) {
  $(id).addEventListener("submit", (event) => {
    event.preventDefault();
    const form = event.currentTarget;
    const submit = event.submitter;
    if (submit) submit.disabled = true;
    perform(async () => {
      try {
        await fn(Object.fromEntries(new FormData(form)), form);
      } finally {
        if (submit) submit.disabled = false;
      }
    });
  });
}

async function startJob(spec) {
  const job = await request("/jobs", { method: "POST", body: spec });
  await loadJobs(job.id);
}

async function loadJobs(preferred) {
  const jobs = await request("/jobs");
  state.jobs = jobs;
  const selected = preferred || jobs.find((job) => job.state === "running")?.id ||
    jobs.find((job) => job.id === state.job)?.id || jobs[0]?.id || "";
  options($("job-select"), jobs.length ? jobs.map((job) => [job.id,
    [label(job.action), job.role, job.card, job.state].filter(Boolean).join(" · ")]) : [["", "No jobs yet"]], selected);
  if (selected !== state.job) watchJob(selected);
  showJob(jobs.find((job) => job.id === state.job));
}

function showJob(job) {
  const running = job?.state === "running";
  $("job-state").textContent = job ? [label(job.state), job.error].filter(Boolean).join(" · ") : "Start a round or select a card to run an agent.";
  $("stop").disabled = !running;
  $("steer").disabled = !running || !job.can_control;
  $("plan").disabled = Boolean(state.jobs.find((item) => item.state === "running"));
  $("step").disabled = $("plan").disabled;
}

function watchJob(id) {
  state.events?.close();
  state.job = id;
  state.output = "";
  $("job-log").textContent = "";
  if (!id) return;
  const events = new EventSource(`${api}/jobs/${path(id)}/events`);
  state.events = events;
  events.addEventListener("job", (event) => {
    const { kind, text } = JSON.parse(event.data);
    if (kind === "state") return;
    if (kind === "control") perform(() => loadJobs(id));
    state.output = (state.output + (kind === "text" ? text : "\n" + text)).slice(-48000);
    const log = $("job-log");
    const follow = log.scrollHeight - log.clientHeight - log.scrollTop < 40;
    log.textContent = state.output;
    if (follow) log.scrollTop = log.scrollHeight;
  });
  events.addEventListener("finished", () => {
    events.close();
    perform(() => loadJobs(id));
    queueRefresh();
  });
}

async function schedule() {
  const current = await request("/scheduler");
  state.schedule = current;
  $("schedule-state").textContent = current.paused ? "Paused" :
    [`Next turn ${date(current.next_at)}`, current.last_role && `Last role ${current.last_role}`, current.error].filter(Boolean).join(" · ");
  const input = $("schedule-form").elements.interval;
  if (document.activeElement !== input && !input.dataset.edited) input.value = current.interval;
  $("schedule-toggle").textContent = current.paused ? "Resume" : "Pause";
}

handleForm("start-form", async (form) => { await request("/sprints", { method: "POST", body: form }); await refresh(); });
handleForm("card-form", async (form, element) => {
  await request("/cards", { method: "POST", body: { ...form, priority: Number(form.priority) } });
  $("new-card-dialog").close();
  element.reset();
  await refresh();
});
handleForm("compose-form", async ({ from, to, ...body }) => {
  await request("/mail", { method: "POST", role: from, body: { ...body, to: to.split(",").map((role) => role.trim()).filter(Boolean) } });
  $("compose-dialog").close();
  notify("Message sent.");
  await refresh();
});
handleForm("steer-form", async ({ message }, form) => {
  await request(`/jobs/${path(state.job)}/steer`, { method: "POST", body: { message } });
  form.reset();
});
handleForm("schedule-form", async ({ interval }, form) => {
  const paused = !state.schedule?.paused;
  await request("/scheduler", { method: "PATCH", body: paused ? { paused } : { paused, interval } });
  delete form.elements.interval.dataset.edited;
  await schedule();
});
$("schedule-form").elements.interval.addEventListener("input", (event) => { event.target.dataset.edited = "true"; });
$("new-card").addEventListener("click", () => {
  options($("card-form").elements.assignee, [["", "Unassigned"], ...state.roles.filter((role) => role !== "user").map((role) => [role, role])], "");
  $("new-card-dialog").showModal();
});
$("compose").addEventListener("click", () => openCompose());
$("job-select").addEventListener("change", (event) => {
  watchJob(event.target.value);
  showJob(state.jobs.find((job) => job.id === state.job));
});
$("plan").addEventListener("click", () => perform(() => startJob({ action: "plan" })));
$("step").addEventListener("click", () => perform(() => startJob({ action: "step" })));
$("stop").addEventListener("click", () => perform(async () => {
  await request(`/jobs/${path(state.job)}/stop`, { method: "POST" });
  await loadJobs(state.job);
}));
for (const dialog of document.querySelectorAll("dialog")) {
  dialog.addEventListener("close", () => dialog.querySelector(".notice")?.remove());
}
window.addEventListener("hashchange", showView);
const changes = new EventSource(api + "/events");
changes.addEventListener("ready", () => { $("connection").textContent = "Live"; queueRefresh(); });
changes.addEventListener("change", queueRefresh);
changes.onerror = () => { $("connection").textContent = "Reconnecting"; };
perform(async () => { await refresh(); await Promise.all([loadJobs(), schedule()]); });
setInterval(() => perform(() => Promise.all([loadJobs(), schedule()])), 2500);
