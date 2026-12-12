const params = new URLSearchParams(location.search);
const folder = params.has("thread") ? "thread" : params.has("role") ? "role" : "all";
const folderValue = params.get(folder);
const items = [...document.querySelectorAll("[data-message]")];
const articles = [...document.querySelectorAll("[data-reading]")];
const folders = [...document.querySelectorAll("[data-folder]")];
const activeFolder = folders.find((link) => link.dataset.folder === folder &&
  (folder === "all" || link.dataset.value === folderValue));

if (activeFolder) {
  activeFolder.setAttribute("aria-current", "page");
  document.querySelector("#folder-title").textContent = activeFolder.textContent.trim();
}

const visible = items.filter((item) => {
  const matches = folder === "all" ||
    (folder === "thread" && item.dataset.thread === folderValue) ||
    (folder === "role" && item.dataset.inboxes.split(" ").includes(folderValue));
  item.hidden = !matches;
  if (matches && folder === "role" && !item.dataset.read.split(" ").includes(folderValue)) {
    item.classList.add("unread");
    const marker = document.createElement("span");
    marker.className = "unread-marker";
    marker.textContent = "Unread";
    item.querySelector("a").append(marker);
  }
  return matches;
});

document.querySelector("#empty-folder").hidden = visible.length > 0;

function selectMessage() {
  const wanted = location.hash.startsWith("#read-")
    ? location.hash.slice("#read-".length)
    : params.get("message");
  const selected = visible.find((item) => item.dataset.message === wanted) ?? visible[0];
  for (const item of items) {
    if (item === selected) {
      item.querySelector("a").setAttribute("aria-current", "true");
    } else {
      item.querySelector("a").removeAttribute("aria-current");
    }
  }
  for (const article of articles) {
    article.hidden = article.dataset.reading !== selected?.dataset.message;
  }
  document.querySelector("#empty-reading").hidden = Boolean(selected);
}

addEventListener("hashchange", selectMessage);
selectMessage();
