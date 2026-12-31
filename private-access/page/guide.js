(() => {
  "use strict";
  const byId = id => document.getElementById(id);
  const types = {
    "macos-arm64": { name: "macOS · Apple Silicon", extensions: ["dmg", "pkg"] },
    "macos-x64": { name: "macOS · Intel", extensions: ["dmg"] },
    "windows-x64": { name: "Windows · x64", extensions: ["exe"] },
    "linux-x64": { name: "Linux · x64", extensions: ["deb"] },
    "linux-arm64": { name: "Linux · ARM64", extensions: ["deb"] }
  };
  let data, current, feedbackTimer, requested = false;
  const language = byId("language");
  const platform = byId("platform");
  const modal = byId("modal");
  const origin = location.origin;
  // Redirects can inherit an old SPA fragment. Never retain or use it for login.
  if (location.hash || location.search) history.replaceState(null, "", location.pathname);
  byId("address").value = origin;
  // Only the actual HTTPS origin may prefill the desktop login form. Never
  // forward a deep link, credentials or a caller-supplied site parameter.
  if (location.protocol === "https:") {
    const launchUrl = "jms2://open?site=" + encodeURIComponent(origin);
    byId("launch").href = byId("reopen").href = launchUrl;
  }

  function normalize(lang) {
    const code = lang.replaceAll("_", "-").toLowerCase();
    if (/^zh-(tw|hk|mo|hant)/.test(code)) return "zh_hant";
    return code.split("-")[0];
  }
  function locale() {
    const cookie = document.cookie.match(/(?:^|;\s*)django_language=([^;]+)/);
    const preferred = [cookie?.[1], ...(navigator.languages || []), navigator.language];
    return preferred.filter(Boolean).map(normalize).find(key => Object.hasOwn(messages, key)) || "en";
  }
  const t = key => messages[language.value][key];
  for (const [key, translations] of Object.entries(messages)) {
    language.add(new Option(translations.language, key));
  }
  language.value = locale();

  function translate() {
    document.documentElement.lang = language.value.replace("_", "-");
    document.title = "JumpServer · " + t("label");
    byId("locale").textContent = t("language");
    for (const el of document.querySelectorAll("[data-text]")) el.textContent = t(el.dataset.text);
    for (const [id, key] of Object.entries({
      showHelp: "help", dismiss: "close", copyAddress: "copy", address: "site", platform: "change"
    })) byId(id).setAttribute("aria-label", t(key));
    render();
  }

  // macOS may report "Intel" on Apple silicon. Never guess a CPU type from that string.
  async function device() {
    const ua = navigator.userAgentData;
    const machine = ua?.platform || navigator.platform || "";
    const os = /android|ipad|iphone/i.test(navigator.userAgent) ||
      (/mac/i.test(machine) && navigator.maxTouchPoints > 1) ? "mobile" :
      /^mac/i.test(machine) ? "macos" : /^win/i.test(machine) ? "windows" :
      /^linux/i.test(machine) ? "linux" : "";
    let arch;
    try {
      const hints = await ua?.getHighEntropyValues(["architecture", "bitness"]);
      if (hints?.bitness === "64") {
        if (hints.architecture === "arm") arch = "arm64";
        if (hints.architecture === "x86") arch = "x64";
      }
    } catch { /* A browser may withhold CPU details. */ }
    return { os, arch };
  }
  const detected = device();
  function matches(item) {
    const { os, arch } = data.device;
    const [system, cpu] = item.platform.split("-");
    return (!os || os === system) && (!arch || arch === cpu);
  }
  function validate(list) {
    if (list?.schema !== 1 || !["preview","release"].includes(list.channel) ||
        typeof list.version !== "string" || !/^[a-z0-9._+-]{1,80}$/i.test(list.version) ||
        !Array.isArray(list.clients)) throw new Error();
    const seen = new Set();
    for (const item of list.clients) {
      if (typeof item?.file !== "string" || typeof item.platform !== "string" ||
          typeof item.sha256 !== "string") throw new Error();
      const ext = item.file.split(".").pop();
      if (!Object.hasOwn(types, item.platform) || seen.has(item.platform) ||
          !types[item.platform].extensions.includes(ext) || !/^[A-Za-z0-9_+-][A-Za-z0-9_+.-]{0,254}$/.test(item.file) ||
          !Number.isSafeInteger(item.bytes) || item.bytes < 1 || !/^[a-f0-9]{64}$/.test(item.sha256)) throw new Error();
      seen.add(item.platform);
    }
  }
  function render() {
    byId("notice").hidden = !!current;
    byId("packages").hidden = !current;
    if (!current) {
      byId("message").textContent = t(data === null ? "failure" : data ? "empty" : "loading");
      byId("retry").hidden = data !== null;
      return;
    }
    const preview = data.channel === "preview";
    byId("preview").hidden = byId("unsigned").hidden = !preview;
    byId("system").textContent = types[current.platform].name;
    const size = new Intl.NumberFormat(document.documentElement.lang, { maximumFractionDigits: 1 }).format(current.bytes / 1048576);
    byId("meta").textContent = [data.version, current.file.split(".").pop().toUpperCase(), size + " MiB"].join("  ·  ");
    byId("download").href = "/download/client/" + current.file;
    byId("download").download = current.file;
    byId("compatibility").textContent = !matches(current) ? t("other") : t("admin");
    byId("filename").textContent = current.file;
    byId("digest").textContent = current.sha256;
  }
  async function load() {
    requested = true;
    current = data = undefined;
    render();
    try {
      const response = await fetch("/download/manifest.json", {
        redirect: "error", credentials: "omit", cache: "no-store", signal: AbortSignal.timeout(10000)
      });
      if (!response.ok) throw new Error();
      const list = await response.json();
      validate(list);
      data = { ...list, device: await detected };
      platform.replaceChildren();
      for (const item of data.clients) platform.add(new Option(types[item.platform].name, item.platform));
      byId("platformPicker").hidden = data.clients.length < 2;
      current = data.clients.find(matches) || data.clients[0];
      if (current) platform.value = current.platform;
    } catch { data = null; }
    render();
  }
  function show(help) {
    byId("feedback").textContent = "";
    byId("dialogTitle").textContent = t(help ? "help" : "hash");
    byId("steps").hidden = !help;
    byId("integrity").hidden = help;
    modal.append(byId("feedback"));
    modal.showModal();
  }
  async function copy(text, field) {
    const el = byId("feedback");
    try {
      await navigator.clipboard.writeText(text);
      el.textContent = t("copied");
    } catch {
      if (field.select) field.select();
      else {
        const range = document.createRange();
        range.selectNodeContents(field);
        const selection = window.getSelection();
        selection.removeAllRanges();
        selection.addRange(range);
      }
      el.textContent = t("manual");
    }
    clearTimeout(feedbackTimer);
    feedbackTimer = setTimeout(() => { el.textContent = ""; }, 2200);
  }
  byId("copyAddress").onclick = () => copy(origin, byId("address"));
  byId("copyHash").onclick = () => copy(current.sha256, byId("digest"));
  byId("verify").onclick = () => show(false);
  byId("showHelp").onclick = () => show(true);
  byId("dismiss").onclick = () => modal.close();
  modal.onclose = () => {
    byId("feedback").textContent = "";
    document.body.append(byId("feedback"));
  };
  language.onchange = translate;
  platform.onchange = () => {
    current = data.clients.find(item => item.platform === platform.value);
    render();
  };
  byId("retry").onclick = load;

  // Browsers don't expose protocol registration. Use a normal link and
  // the original click gesture. If the page stays in front, offer the
  // package picker without forcing a download or claiming to detect an app.
  let fallback;
  function stopWaiting() {
    clearTimeout(fallback);
  }
  function downloads() {
    stopWaiting();
    byId("start").hidden = true;
    byId("downloads").hidden = false;
    byId("clientHeading").focus({ preventScroll: true });
    if (!requested) load();
  }
  function launch(event) {
    if (event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return;
    stopWaiting();
    byId("downloads").hidden = true;
    byId("start").hidden = false;
    fallback = setTimeout(() => {
      if (!document.hidden && document.hasFocus() && !modal.open) downloads();
    }, 2400);
  }
  byId("launch").onclick = byId("reopen").onclick = launch;
  byId("showDownloads").onclick = downloads;
  window.addEventListener("blur", stopWaiting);
  window.addEventListener("pagehide", stopWaiting);
  document.addEventListener("visibilitychange", stopWaiting);
  translate();
})();
