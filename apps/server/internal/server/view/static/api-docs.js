(function () {
  const page = document.querySelector(".api-docs-page");
  if (!page) {
    return;
  }

  const filter = page.querySelector("[data-api-filter]");
  const count = page.querySelector("[data-api-count]");
  const empty = page.querySelector("[data-api-empty]");
  const groups = Array.from(page.querySelectorAll("[data-api-group]"));
  const navLinks = Array.from(page.querySelectorAll('.api-docs-nav a[href^="#"]'));
  const endpoints = Array.from(page.querySelectorAll("[data-api-endpoint]"), (element) => ({
    element,
    searchText: [
      element.dataset.method,
      element.dataset.apiSearch || element.textContent,
      element.querySelector("summary")?.textContent,
    ].join(" ").toLowerCase(),
  }));

  function updateFilter() {
    const query = (filter?.value || "").trim().toLowerCase();
    const words = query ? query.split(/\s+/) : [];
    let matches = 0;

    for (const { element, searchText } of endpoints) {
      const visible = words.every((word) => searchText.includes(word));
      element.hidden = !visible;
      if (visible) {
        matches += 1;
      }
    }
    for (const group of groups) {
      group.hidden = !group.querySelector("[data-api-endpoint]:not([hidden])");
    }

    if (count) {
      count.textContent = query ? `找到 ${matches} / ${endpoints.length} 个接口` : `${endpoints.length} 个接口`;
    }
    if (empty) {
      empty.hidden = matches !== 0;
    }
  }

  if (filter instanceof HTMLInputElement) {
    filter.addEventListener("input", updateFilter);
    filter.addEventListener("keydown", (event) => {
      if (event.key === "Escape" && filter.value) {
        filter.value = "";
        updateFilter();
      }
    });
    updateFilter();
  }

  function syncHash() {
    let id;
    try {
      id = decodeURIComponent(window.location.hash.slice(1));
    } catch {
      return;
    }

    const target = document.getElementById(id);
    const endpoint = target?.closest("[data-api-endpoint]");
    const group = target?.closest("[data-api-group]");
    const reveal = endpoint?.hidden || group?.hidden;
    if (filter instanceof HTMLInputElement && reveal) {
      filter.value = "";
      updateFilter();
    }
    if (endpoint instanceof HTMLDetailsElement) {
      endpoint.open = true;
    }
    if (endpoint || reveal) {
      requestAnimationFrame(() => target.scrollIntoView({ block: "start" }));
    }

    const activeID = group?.id || group?.querySelector("h3[id]")?.id || id;
    for (const link of navLinks) {
      if (link.hash === `#${activeID}`) {
        link.setAttribute("aria-current", "location");
      } else {
        link.removeAttribute("aria-current");
      }
    }
  }

  function copyWithSelection(text, button) {
    if (typeof document.execCommand !== "function") {
      return false;
    }
    const input = document.createElement("textarea");
    input.value = text;
    input.readOnly = true;
    input.style.cssText = "position:fixed;top:0;left:0;opacity:0";
    page.append(input);
    input.select();
    try {
      return document.execCommand("copy");
    } catch {
      return false;
    } finally {
      input.remove();
      button.focus({ preventScroll: true });
    }
  }

  function selectExample(example) {
    const selection = window.getSelection();
    if (!selection) {
      return false;
    }
    const range = document.createRange();
    range.selectNodeContents(example);
    selection.removeAllRanges();
    selection.addRange(range);
    return true;
  }

  const copyTimers = new WeakMap();
  for (const button of page.querySelectorAll("[data-api-copy]")) {
    const example = document.getElementById(button.dataset.apiCopy);
    if (!example) {
      button.hidden = true;
      continue;
    }
    button.hidden = false;
    const buttonLabel = button.textContent;
    button.addEventListener("click", async () => {
      const text = example.textContent.trim();
      const status = button.closest(".api-docs-code-block")?.querySelector("[data-api-copy-status]");
      let copied = false;
      if (navigator.clipboard?.writeText) {
        try {
          await navigator.clipboard.writeText(text);
          copied = true;
        } catch {
          // Prioritize the native clipboard API when available.
        }
      }
      if (!copied) {
        copied = copyWithSelection(text, button);
      }

      clearTimeout(copyTimers.get(button));
      if (copied) {
        button.dataset.copyState = "success";
        button.textContent = "已复制";
      } else {
        delete button.dataset.copyState;
        button.textContent = "手动复制";
      }
      const message = copied ? "已复制示例" : selectExample(example) ? "已选中示例，请手动复制。" : "请手动复制示例。";
      if (status) {
        status.textContent = message;
      }
      copyTimers.set(button, setTimeout(() => {
        delete button.dataset.copyState;
        button.textContent = buttonLabel;
        if (status?.textContent === message) {
          status.textContent = "";
        }
      }, 2800));
    });
  }

  for (const controls of page.querySelectorAll("[data-api-enhanced]")) {
    controls.hidden = false;
  }
  page.dataset.apiReady = "";
  window.addEventListener("hashchange", syncHash);
  syncHash();
})();
