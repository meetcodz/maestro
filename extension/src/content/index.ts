import type {
  BrowserClickPayload,
  BrowserGetPageContentPayload,
  BrowserPressKeyPayload,
  BrowserResultPayload,
  BrowserScrollPayload,
  BrowserTextTargetPayload,
  BrowserTypePayload,
  PageCard,
  PageElement,
} from "../messaging/protocol";

const MAX_CHUNK_CHARS = 5000;
const MAX_READABLE_TOTAL = 40000;
const MAX_SELECTED_CHARS = 2000;
const MAX_ELEMENTS = 75;
const MAX_HEADER_ELEMENTS = 18;
const MAX_HEADINGS = 15;
const MAX_CARDS = 12;
const SKIP_TAGS = new Set(["SCRIPT", "STYLE", "NOSCRIPT", "SVG", "TEMPLATE"]);
const NOISE_LABELS = new Set([
  "Skip to content",
  "Give feedback",
  "Open column options",
  "Action menu",
]);

type ContentAction =
  | { action: "get_page_content"; payload?: BrowserGetPageContentPayload }
  | { action: "get_elements" }
  | { action: "click"; payload: BrowserClickPayload }
  | { action: "click_text"; payload: BrowserTextTargetPayload }
  | { action: "type"; payload: BrowserTypePayload }
  | { action: "scroll"; payload: BrowserScrollPayload }
  | { action: "scroll_to_text"; payload: BrowserTextTargetPayload }
  | { action: "find_elements"; payload: BrowserTextTargetPayload }
  | { action: "press_key"; payload: BrowserPressKeyPayload }
  | { action: "show_marks" }
  | { action: "clear_marks" };

const SOM_LAYER_ID = "__maestro_som_layer";

function highlightElement(el: Element): void {
  if (!(el instanceof HTMLElement)) return;
  const prevOutline = el.style.outline;
  const prevOutlineOffset = el.style.outlineOffset;
  const prevTransition = el.style.transition;
  el.style.transition = "outline-color 0.2s ease";
  el.style.outline = "2px solid #4f8cff";
  el.style.outlineOffset = "2px";
  window.setTimeout(() => {
    el.style.outline = prevOutline;
    el.style.outlineOffset = prevOutlineOffset;
    el.style.transition = prevTransition;
  }, 850);
}

interface CopilotContentGlobals {
  __copilotContentInstalled?: boolean;
  __copilotElementMap?: Map<string, Element>;
}

const globals = globalThis as unknown as CopilotContentGlobals;
if (!globals.__copilotElementMap) {
  globals.__copilotElementMap = new Map<string, Element>();
}
const elementMap = globals.__copilotElementMap;
let domToRefMap = new WeakMap<Element, string>();
let nextRefCounter = 1;

function isElementVisible(el: Element): boolean {
  const htmlEl = el as HTMLElement;
  if (htmlEl.hidden || el.getAttribute("aria-hidden") === "true") {
    return false;
  }
  if ((el as HTMLButtonElement).disabled) {
    return false;
  }
  const style = window.getComputedStyle(el);
  if (style.display === "none" || style.visibility === "hidden") {
    return false;
  }
  const rect = el.getBoundingClientRect();
  return rect.width > 0 && rect.height > 0;
}

function isYouTubeWatchPage(): boolean {
  return (
    location.hostname.includes("youtube.com") && location.pathname === "/watch"
  );
}

function extractFullReadableText(): string {
  if (isYouTubeWatchPage()) {
    const watchRoot =
      document.querySelector("ytd-watch-metadata") ||
      document.querySelector("#above-the-fold") ||
      document.querySelector("#primary");
    if (watchRoot) {
      const parts: string[] = [];
      let totalLen = 0;
      const walker = document.createTreeWalker(watchRoot, NodeFilter.SHOW_TEXT, {
        acceptNode(node) {
          const parent = node.parentElement;
          if (!parent) return NodeFilter.FILTER_REJECT;
          if (SKIP_TAGS.has(parent.tagName)) return NodeFilter.FILTER_REJECT;
          if (
            parent.closest(
              "[hidden], [aria-hidden='true'], script, style, noscript, #secondary, #related, ytd-watch-next-secondary-results-renderer, ytd-reel-shelf-renderer"
            )
          ) {
            return NodeFilter.FILTER_REJECT;
          }
          return NodeFilter.FILTER_ACCEPT;
        },
      });
      let current = walker.nextNode();
      while (current && totalLen < MAX_READABLE_TOTAL) {
        const cleaned = (current.textContent ?? "").replace(/\s+/g, " ").trim();
        if (cleaned.length > 0) {
          parts.push(cleaned);
          totalLen += cleaned.length + 1;
        }
        current = walker.nextNode();
      }
      const watchText = parts.join(" ").slice(0, MAX_READABLE_TOTAL);
      if (watchText.length > 0) {
        return watchText;
      }
    }
  }

  const candidates = Array.from(
    document.querySelectorAll("main, article, [role='main']")
  );
  let root: Element | null = null;
  for (const cand of candidates) {
    if ((cand.textContent?.trim().length ?? 0) >= 200) {
      root = cand;
      break;
    }
  }
  if (!root) {
    root = document.body;
  }
  if (!root) {
    return "";
  }

  const parts: string[] = [];
  let totalLen = 0;

  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (!parent) return NodeFilter.FILTER_REJECT;
      if (SKIP_TAGS.has(parent.tagName)) return NodeFilter.FILTER_REJECT;
      if (parent.closest("[hidden], [aria-hidden='true'], script, style, noscript")) {
        return NodeFilter.FILTER_REJECT;
      }
      return NodeFilter.FILTER_ACCEPT;
    },
  });

  let current = walker.nextNode();
  while (current && totalLen < MAX_READABLE_TOTAL) {
    const cleaned = (current.textContent ?? "").replace(/\s+/g, " ").trim();
    if (cleaned.length > 0) {
      parts.push(cleaned);
      totalLen += cleaned.length + 1;
    }
    current = walker.nextNode();
  }

  return parts.join(" ").slice(0, MAX_READABLE_TOTAL);
}

function extractHeadings(): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  const nodes = Array.from(document.querySelectorAll("h1, h2, h3"));
  for (const h of nodes) {
    if (out.length >= MAX_HEADINGS) break;
    if (!isElementVisible(h)) continue;
    const text = ((h as HTMLElement).innerText || h.textContent || "")
      .replace(/[\uE000-\uF8FF]/g, "")
      .replace(/\s+/g, " ")
      .trim()
      .slice(0, 90);
    if (!text) continue;
    const entry = `${h.tagName}: ${text}`;
    if (seen.has(entry)) continue;
    seen.add(entry);
    out.push(entry);
  }
  return out;
}

function getAriaLabelledByText(el: Element): string {
  const ids = (el.getAttribute("aria-labelledby") ?? "").trim().split(/\s+/);
  if (ids.length === 0 || !ids[0]) return "";
  const parts: string[] = [];
  for (const id of ids) {
    const target = document.getElementById(id);
    const txt = (target?.textContent ?? "").replace(/\s+/g, " ").trim();
    if (txt) parts.push(txt);
  }
  return parts.join(" ").trim();
}

function getElementLabel(el: Element): string {
  const htmlEl = el as HTMLElement;
  const inputEl = el as HTMLInputElement;
  const aria = (
    el.getAttribute("aria-label") ||
    getAriaLabelledByText(el) ||
    ""
  )
    .replace(/\s+/g, " ")
    .trim();
  const imgAlt = (el.querySelector("img[alt]")?.getAttribute("alt") ?? "")
    .replace(/\s+/g, " ")
    .trim();
  const svgLabel = (
    el.querySelector("svg[aria-label]")?.getAttribute("aria-label") ||
    el.querySelector("svg title")?.textContent ||
    ""
  )
    .replace(/\s+/g, " ")
    .trim();
  const text = (
    inputEl.placeholder ||
    htmlEl.innerText ||
    el.textContent ||
    el.getAttribute("title") ||
    el.getAttribute("data-tooltip") ||
    svgLabel ||
    el.getAttribute("name") ||
    ""
  )
    .replace(/\s+/g, " ")
    .trim();

  let combined = aria || text || imgAlt;
  if (aria && text && !aria.toLowerCase().includes(text.toLowerCase()) && text.length <= 35) {
    combined = `${aria} (${text})`;
  } else if (!text && imgAlt && aria && !aria.toLowerCase().includes(imgAlt.toLowerCase())) {
    combined = `${aria} (${imgAlt})`;
  }
  return combined
    .replace(/[\uE000-\uF8FF]/g, "")
    .replace(/\(\s*\)/g, "")
    .replace(/\s+/g, " ")
    .trim()
    .slice(0, 80);
}

function getElementHints(el: Element): string | undefined {
  const hints: string[] = [];
  const tag = el.tagName.toLowerCase();
  if (
    tag === "input" ||
    tag === "textarea" ||
    (el instanceof HTMLElement && el.isContentEditable)
  ) {
    hints.push("typeable");
  }
  const isButtonLike = tag === "button" || el.getAttribute("role") === "button";
  const hasAvatar =
    isButtonLike &&
    Boolean(
      el.querySelector("img.avatar, img[src*='avatars'], [data-testid*='avatar']") ||
        el.hasAttribute("data-login")
    );
  const hasPopup = el.getAttribute("aria-haspopup");
  const expanded = el.getAttribute("aria-expanded");

  if (hasAvatar) {
    hints.push("account/profile menu");
  } else if (hasPopup === "menu" || hasPopup === "true" || expanded !== null) {
    hints.push("menu");
  }
  if (expanded === "true") {
    hints.push("expanded");
  }
  return hints.length > 0 ? hints.join(", ") : undefined;
}

function isInOpenOverlay(el: Element): boolean {
  return Boolean(
    el.closest("[role='dialog'], [role='menu'], [aria-modal='true'], dialog[open]")
  );
}

function getElementRegion(el: Element): string {
  if (isInOpenOverlay(el)) {
    return "overlay";
  }
  if (el.closest("footer, [role='contentinfo']")) {
    return "footer";
  }
  if (el.closest("header, nav, [role='banner'], [role='navigation']")) {
    return "header";
  }
  if (el.closest("aside, [role='complementary']")) {
    return "sidebar";
  }
  if (el.closest("main, article, [role='main'], [role='search']")) {
    return "main";
  }
  return "page";
}

function isTypeableElement(el: Element): boolean {
  if (el instanceof HTMLTextAreaElement) {
    return true;
  }
  if (el instanceof HTMLInputElement) {
    const blocked = new Set(["hidden", "button", "submit", "reset", "checkbox", "radio", "file", "image"]);
    return !blocked.has((el.type || "text").toLowerCase());
  }
  return el instanceof HTMLElement && el.isContentEditable;
}

function queryVisibleInteractive(): Element[] {
  const selector =
    'a[href], button, input:not([type="hidden"]), textarea, select, [role="button"], [role="link"], [role="menuitem"], [role="textbox"], [role="searchbox"], [contenteditable="true"], summary';
  return Array.from(document.querySelectorAll(selector)).filter((el) =>
    isElementVisible(el)
  );
}

function createPageElementRecord(ref: string, el: Element): PageElement | null {
  const label = getElementLabel(el);
  const tag = el.tagName.toLowerCase();
  if (!label && tag !== "input" && tag !== "textarea") {
    return null;
  }
  if (NOISE_LABELS.has(label) || /^#\d+$/.test(label)) {
    return null;
  }

  const inputType = el instanceof HTMLInputElement ? el.type : undefined;
  const resolvedHref =
    el instanceof HTMLAnchorElement &&
    (el.href.startsWith("http://") || el.href.startsWith("https://"))
      ? el.href
      : undefined;

  let valuePreview: string | undefined;
  if (
    (el instanceof HTMLInputElement && el.type !== "password") ||
    el instanceof HTMLTextAreaElement
  ) {
    const v = el.value.trim();
    if (v) {
      valuePreview = v.slice(0, 60);
    }
  }

  return {
    ref,
    tag,
    type: inputType,
    region: getElementRegion(el),
    label: label || `(${tag})`,
    hints: getElementHints(el),
    href: resolvedHref && resolvedHref.length <= 140 ? resolvedHref : undefined,
    value: valuePreview,
  };
}

function buildElementSnapshot(): {
  elements: PageElement[];
  cards: PageCard[];
} {
  elementMap.clear();
  domToRefMap = new WeakMap<Element, string>();
  nextRefCounter = 1;
  const candidates = queryVisibleInteractive();

  const vh = window.innerHeight || 800;
  const overlays: Element[] = [];
  const headers: Element[] = [];
  const mains: Element[] = [];
  const sidebars: Element[] = [];
  const footers: Element[] = [];

  for (const el of candidates) {
    const region = getElementRegion(el);
    if (region === "overlay") overlays.push(el);
    else if (region === "header") headers.push(el);
    else if (region === "sidebar") sidebars.push(el);
    else if (region === "footer") footers.push(el);
    else mains.push(el);
  }

  const sortByViewportThenTop = (a: Element, b: Element) => {
    const ra = a.getBoundingClientRect();
    const rb = b.getBoundingClientRect();
    const aInView = ra.bottom >= 0 && ra.top <= vh + 200;
    const bInView = rb.bottom >= 0 && rb.top <= vh + 200;
    if (aInView !== bInView) {
      return aInView ? -1 : 1;
    }
    return ra.top - rb.top;
  };

  overlays.sort(sortByViewportThenTop);
  headers.sort((a, b) => {
    const aKey = isTypeableElement(a) || getElementHints(a)?.includes("account/profile") || /search|profile|repo|pull|issue/i.test(getElementLabel(a));
    const bKey = isTypeableElement(b) || getElementHints(b)?.includes("account/profile") || /search|profile|repo|pull|issue/i.test(getElementLabel(b));
    if (aKey !== bKey) return aKey ? -1 : 1;
    return sortByViewportThenTop(a, b);
  });
  mains.sort(sortByViewportThenTop);
  sidebars.sort(sortByViewportThenTop);
  footers.sort(sortByViewportThenTop);

  const indexed: PageElement[] = [];

  const registerElement = (el: Element): string | null => {
    const existing = domToRefMap.get(el);
    if (existing) return existing;

    const tentativeRef = `e${nextRefCounter}`;
    const record = createPageElementRecord(tentativeRef, el);
    if (!record) {
      return null;
    }

    nextRefCounter++;
    elementMap.set(tentativeRef, el);
    domToRefMap.set(el, tentativeRef);
    indexed.push(record);
    return tentativeRef;
  };

  for (const el of overlays) {
    if (indexed.length >= MAX_ELEMENTS) break;
    registerElement(el);
  }

  let headerCount = 0;
  for (const el of headers) {
    if (indexed.length >= MAX_ELEMENTS || headerCount >= MAX_HEADER_ELEMENTS) break;
    if (registerElement(el)) headerCount++;
  }

  for (const el of mains) {
    if (indexed.length >= MAX_ELEMENTS) break;
    registerElement(el);
  }
  for (const el of sidebars) {
    if (indexed.length >= MAX_ELEMENTS) break;
    registerElement(el);
  }
  for (const el of footers) {
    if (indexed.length >= MAX_ELEMENTS) break;
    registerElement(el);
  }

  const cards = extractResultCards(registerElement);
  return { elements: indexed, cards };
}

function extractResultCards(
  registerElement: (el: Element) => string | null
): PageCard[] {
  const cardSelector = [
    ".tF2Cxc",
    ".MjjYud > div > div",
    "ytd-video-renderer",
    "ytd-rich-item-renderer",
    "shreddit-post",
    "[data-testid='post-container']",
    "[data-testid='results-list'] > div",
    "[data-testid='list-view-item']",
    ".js-issue-row",
    ".search-list > li",
    "#user-repositories-list li",
    "li[itemprop='owns']",
    "#search-results-list li",
    ".Box-row",
    "div[role='article']",
    "article",
  ].join(", ");

  const onYouTubeWatch = isYouTubeWatchPage();
  const containers = Array.from(document.querySelectorAll(cardSelector)).filter(
    (c) =>
      isElementVisible(c) &&
      !isInOpenOverlay(c) &&
      (!onYouTubeWatch ||
        !c.closest("#secondary, #related, ytd-watch-next-secondary-results-renderer"))
  );

  const cards: PageCard[] = [];
  const seenRefs = new Set<string>();

  for (const card of containers) {
    if (cards.length >= MAX_CARDS) break;

    const primaryLink =
      card.querySelector("a[itemprop='name codeRepository']") ||
      card.querySelector("a:has(h3)") ||
      card.querySelector("a#video-title") ||
      card.querySelector("a.js-navigation-open[href]") ||
      card.querySelector("a[data-testid*='title'][href]") ||
      card.querySelector("h1 a[href], h2 a[href], h3 a[href]") ||
      card.querySelector("a[href*='/watch?v=']") ||
      card.querySelector("a.hfpxzc") ||
      Array.from(card.querySelectorAll("a[href]")).find((a) => {
        const href = a.getAttribute("href") ?? "";
        const lbl = getElementLabel(a);
        return lbl.length >= 3 && href !== "#" && !href.startsWith("javascript:");
      });

    if (!primaryLink || !isElementVisible(primaryLink)) continue;

    const title = getElementLabel(primaryLink);
    if (!title || NOISE_LABELS.has(title)) continue;

    const ref = registerElement(primaryLink);
    if (!ref || seenRefs.has(ref)) continue;
    seenRefs.add(ref);

    const rawText = ((card as HTMLElement).innerText || card.textContent || "")
      .replace(/[\uE000-\uF8FF]/g, "")
      .replace(/\s+/g, " ")
      .trim();
    const meta = rawText
      .replace(title, "")
      .replace(/\s+/g, " ")
      .trim()
      .slice(0, 100);

    const resolvedHref =
      primaryLink instanceof HTMLAnchorElement &&
      (primaryLink.href.startsWith("http://") ||
        primaryLink.href.startsWith("https://"))
        ? primaryLink.href
        : undefined;

    cards.push({
      index: cards.length + 1,
      ref,
      title,
      meta: meta || undefined,
      href: resolvedHref && resolvedHref.length <= 140 ? resolvedHref : undefined,
    });
  }

  return cards;
}

function handleGetPageContent(
  payload?: BrowserGetPageContentPayload
): BrowserResultPayload {
  const selected = (window.getSelection()?.toString() ?? "")
    .replace(/\s+/g, " ")
    .trim()
    .slice(0, MAX_SELECTED_CHARS);

  const fullText = extractFullReadableText();
  const offset = Math.max(0, Math.min(payload?.offset ?? 0, fullText.length));
  const chunk = fullText.slice(offset, offset + MAX_CHUNK_CHARS);
  const hasMore = offset + chunk.length < fullText.length;

  const { elements, cards } = buildElementSnapshot();

  return {
    success: true,
    url: location.href,
    title: document.title,
    selected_text: selected,
    content: chunk,
    headings: extractHeadings(),
    cards,
    elements,
    total_length: fullText.length,
    offset,
    has_more: hasMore,
  };
}

function handleGetElements(): BrowserResultPayload {
  const { elements, cards } = buildElementSnapshot();
  return {
    success: true,
    url: location.href,
    title: document.title,
    headings: extractHeadings(),
    cards,
    elements,
  };
}

function handleClearMarks(): BrowserResultPayload {
  document.getElementById(SOM_LAYER_ID)?.remove();
  return {
    success: true,
    url: location.href,
    title: document.title,
  };
}

function handleShowMarks(): BrowserResultPayload {
  handleClearMarks();
  const { elements } = buildElementSnapshot();
  const layer = document.createElement("div");
  layer.id = SOM_LAYER_ID;
  layer.style.position = "fixed";
  layer.style.inset = "0";
  layer.style.pointerEvents = "none";
  layer.style.zIndex = "2147483647";

  for (const item of elements) {
    const el = elementMap.get(item.ref);
    if (!el || !el.isConnected) continue;
    const rect = el.getBoundingClientRect();
    if (
      rect.width <= 0 ||
      rect.height <= 0 ||
      rect.bottom <= 0 ||
      rect.right <= 0 ||
      rect.top >= window.innerHeight ||
      rect.left >= window.innerWidth
    ) {
      continue;
    }

    const badge = document.createElement("div");
    badge.textContent = `[${item.ref}]`;
    badge.style.position = "fixed";
    badge.style.top = `${Math.max(2, Math.min(window.innerHeight - 18, rect.top))}px`;
    badge.style.left = `${Math.max(2, Math.min(window.innerWidth - 36, rect.left))}px`;
    badge.style.background = "#4f8cff";
    badge.style.color = "#ffffff";
    badge.style.border = "1px solid #0b1020";
    badge.style.borderRadius = "4px";
    badge.style.font = "700 11px/1.2 ui-monospace, SFMono-Regular, Menlo, monospace";
    badge.style.padding = "1px 4px";
    badge.style.boxShadow = "0 1px 3px rgba(0, 0, 0, 0.45)";
    badge.style.pointerEvents = "none";
    layer.appendChild(badge);
  }

  (document.documentElement || document.body).appendChild(layer);
  return {
    success: true,
    url: location.href,
    title: document.title,
    elements,
  };
}

function clickDOMElement(el: Element, refOrQuery: string): BrowserResultPayload {
  const anchor = el.closest("a[href]") as HTMLAnchorElement | null;
  const expectedUrl =
    anchor?.href &&
    (anchor.href.startsWith("http://") || anchor.href.startsWith("https://")) &&
    anchor.href !== location.href
      ? anchor.href
      : undefined;

  el.scrollIntoView({ block: "center", behavior: "instant" });
  highlightElement(el);
  if (el instanceof HTMLElement) {
    el.focus();
    el.click();
  } else {
    el.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
  }

  return {
    success: true,
    url: location.href,
    title: document.title,
    expected_url: expectedUrl,
    message: `Clicked ${refOrQuery} (${getElementLabel(el) || el.tagName.toLowerCase()}).`,
  };
}

function handleClick(payload: BrowserClickPayload): BrowserResultPayload {
  const el = elementMap.get(payload.element_ref);
  if (!el || !el.isConnected) {
    return {
      success: false,
      error: `Element ${payload.element_ref} is no longer on the page; call get_page_content again.`,
    };
  }
  return clickDOMElement(el, payload.element_ref);
}

function handleClickText(payload: BrowserTextTargetPayload): BrowserResultPayload {
  const needle = payload.text.trim().toLowerCase();
  if (!needle) {
    return { success: false, error: "text cannot be empty" };
  }

  const candidates = queryVisibleInteractive().filter((el) => {
    const label = getElementLabel(el);
    return label && !NOISE_LABELS.has(label);
  });

  let best: Element | null = null;
  let bestScore = -1;

  for (const el of candidates) {
    const label = getElementLabel(el).toLowerCase();
    const href =
      el instanceof HTMLAnchorElement
        ? (el.getAttribute("href") ?? "").toLowerCase()
        : "";
    if (!label.includes(needle) && !href.includes(needle)) {
      continue;
    }

    let score = 1;
    if (label === needle) {
      score += 100;
    } else if (label.startsWith(needle)) {
      score += 40;
    } else if (label.includes(needle)) {
      score += 20;
    }
    if (isInOpenOverlay(el)) {
      score += 15;
    }
    if (el.tagName === "A" || el.tagName === "BUTTON") {
      score += 5;
    }

    if (score > bestScore) {
      bestScore = score;
      best = el;
    }
  }

  if (!best) {
    return {
      success: false,
      error: `No visible clickable element matched "${payload.text}".`,
    };
  }

  return clickDOMElement(best, `"${payload.text}"`);
}

function handleScrollToText(payload: BrowserTextTargetPayload): BrowserResultPayload {
  const needle = payload.text.trim().toLowerCase();
  if (!needle || !document.body) {
    return { success: false, error: "text cannot be empty" };
  }

  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT, {
    acceptNode(node) {
      const parent = node.parentElement;
      if (!parent || SKIP_TAGS.has(parent.tagName)) return NodeFilter.FILTER_REJECT;
      if (parent.closest("[hidden], [aria-hidden='true'], script, style, noscript")) {
        return NodeFilter.FILTER_REJECT;
      }
      return NodeFilter.FILTER_ACCEPT;
    },
  });

  let current = walker.nextNode();
  while (current) {
    const txt = (current.textContent ?? "").toLowerCase();
    if (txt.includes(needle) && current.parentElement && isElementVisible(current.parentElement)) {
      current.parentElement.scrollIntoView({ block: "center", behavior: "instant" });
      highlightElement(current.parentElement);
      return {
        success: true,
        url: location.href,
        title: document.title,
        message: `Scrolled to "${payload.text}".`,
      };
    }
    current = walker.nextNode();
  }

  const blocks = Array.from(
    document.querySelectorAll("h1, h2, h3, h4, a, button, [role='tab'], [role='heading'], summary")
  );
  for (const el of blocks) {
    if (!isElementVisible(el)) continue;
    const collapsed = ((el as HTMLElement).innerText || el.textContent || "")
      .replace(/\s+/g, " ")
      .trim()
      .toLowerCase();
    if (collapsed.includes(needle)) {
      el.scrollIntoView({ block: "center", behavior: "instant" });
      highlightElement(el);
      return {
        success: true,
        url: location.href,
        title: document.title,
        message: `Scrolled to "${payload.text}".`,
      };
    }
  }

  return {
    success: false,
    error: `Could not find visible text "${payload.text}" on this page.`,
  };
}

function setNativeInputValue(
  el: HTMLInputElement | HTMLTextAreaElement,
  value: string
): void {
  const proto =
    el instanceof HTMLTextAreaElement
      ? HTMLTextAreaElement.prototype
      : HTMLInputElement.prototype;
  const descriptor = Object.getOwnPropertyDescriptor(proto, "value");
  if (descriptor?.set) {
    descriptor.set.call(el, value);
  } else {
    el.value = value;
  }
}

function resolveTypeableTarget(targetQuery: string): { el: Element; ref: string } | null {
  const needle = targetQuery.trim().toLowerCase();
  if (!needle) return null;

  let bestEl: Element | null = null;
  let bestScore = -1;
  for (const el of queryVisibleInteractive()) {
    if (!isTypeableElement(el)) continue;
    const label = getElementLabel(el).toLowerCase();
    const placeholder = (el.getAttribute("placeholder") ?? "").toLowerCase();
    const aria = (el.getAttribute("aria-label") ?? "").toLowerCase();
    const name = (el.getAttribute("name") ?? "").toLowerCase();
    const haystacks = [label, aria, placeholder, name].filter(Boolean);

    let score = -1;
    for (const h of haystacks) {
      if (h === needle) score = Math.max(score, 120);
      else if (h.startsWith(needle)) score = Math.max(score, 70);
      else if (h.includes(needle)) score = Math.max(score, 40);
    }
    if (score < 0) continue;

    if (isInOpenOverlay(el)) score += 25;
    if (score > bestScore) {
      bestScore = score;
      bestEl = el;
    }
  }
  if (!bestEl) return null;

  let ref = domToRefMap.get(bestEl);
  if (!ref) {
    ref = `e${nextRefCounter++}`;
    elementMap.set(ref, bestEl);
    domToRefMap.set(bestEl, ref);
  }
  return { el: bestEl, ref };
}

function handleType(payload: BrowserTypePayload): BrowserResultPayload {
  let activeRef = payload.element_ref ?? "";
  let el = activeRef ? elementMap.get(activeRef) : undefined;

  if ((!el || !el.isConnected || !isTypeableElement(el)) && payload.target) {
    const resolved = resolveTypeableTarget(payload.target);
    if (resolved) {
      el = resolved.el;
      activeRef = resolved.ref;
    }
  }

  if (!el || !el.isConnected) {
    const typeableHints = buildElementSnapshot()
      .elements.filter((item) => item.hints?.includes("typeable"))
      .slice(0, 8)
      .map((item) => `[${item.ref}] ${item.tag} "${item.label}"`)
      .join(", ");
    return {
      success: false,
      error: typeableHints
        ? `Target input (${payload.target || payload.element_ref || "unknown"}) was not found. Current [typeable] fields: ${typeableHints}`
        : `Element ${payload.element_ref || payload.target || ""} is not on the page; call get_page_content again.`,
    };
  }

  el.scrollIntoView({ block: "center", behavior: "instant" });
  highlightElement(el);
  if (el instanceof HTMLElement) {
    el.focus();
  }

  if (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) {
    setNativeInputValue(el, payload.text);
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));

    if (payload.press_enter) {
      const enterInit: KeyboardEventInit = {
        key: "Enter",
        code: "Enter",
        keyCode: 13,
        which: 13,
        bubbles: true,
        cancelable: true,
      };
      const notCanceled = el.dispatchEvent(new KeyboardEvent("keydown", enterInit));
      el.dispatchEvent(new KeyboardEvent("keypress", enterInit));
      el.dispatchEvent(new KeyboardEvent("keyup", enterInit));
      const isAutocomplete =
        el.hasAttribute("aria-autocomplete") || el.getAttribute("role") === "combobox";
      if (notCanceled && !isAutocomplete && el.form) {
        if (typeof el.form.requestSubmit === "function") {
          el.form.requestSubmit();
        } else {
          el.form.submit();
        }
      }
    }
  } else if (el instanceof HTMLElement && el.isContentEditable) {
    el.innerText = payload.text;
    el.dispatchEvent(new Event("input", { bubbles: true }));
    el.dispatchEvent(new Event("change", { bubbles: true }));
  } else {
    const typeableHints = buildElementSnapshot()
      .elements.filter((item) => item.hints?.includes("typeable"))
      .slice(0, 8)
      .map((item) => `[${item.ref}] ${item.tag} "${item.label}"`)
      .join(", ");
    return {
      success: false,
      error: typeableHints
        ? `Element ${activeRef} (${el.tagName.toLowerCase()} "${getElementLabel(el)}") is not a text input. Current [typeable] fields: ${typeableHints}`
        : `Element ${activeRef} is not a text input.`,
    };
  }

  return {
    success: true,
    url: location.href,
    title: document.title,
    message: `Typed into ${activeRef} (${getElementLabel(el) || el.tagName.toLowerCase()}).`,
  };
}

function handleFindElements(payload: BrowserTextTargetPayload): BrowserResultPayload {
  const needle = payload.text.trim().toLowerCase();
  if (!needle) {
    return { success: false, error: "query text cannot be empty" };
  }

  const scored: { el: Element; score: number }[] = [];
  for (const el of queryVisibleInteractive()) {
    const label = getElementLabel(el).toLowerCase();
    const href = el instanceof HTMLAnchorElement ? el.href.toLowerCase() : "";
    const placeholder = (el.getAttribute("placeholder") ?? "").toLowerCase();
    const name = (el.getAttribute("name") ?? "").toLowerCase();

    if (
      !label.includes(needle) &&
      !href.includes(needle) &&
      !placeholder.includes(needle) &&
      !name.includes(needle)
    ) {
      continue;
    }

    let score = 10;
    if (label === needle) score += 100;
    else if (label.startsWith(needle)) score += 50;
    else if (label.includes(needle)) score += 30;
    if (isInOpenOverlay(el)) score += 25;
    const reg = getElementRegion(el);
    if (reg === "main" || reg === "page") score += 15;
    scored.push({ el, score });
  }

  scored.sort((a, b) => b.score - a.score);

  const matched: PageElement[] = [];
  for (const item of scored) {
    if (matched.length >= 20) break;
    let ref = domToRefMap.get(item.el);
    if (!ref) {
      ref = `e${nextRefCounter++}`;
    }
    const rec = createPageElementRecord(ref, item.el);
    if (!rec) continue;
    elementMap.set(ref, item.el);
    domToRefMap.set(item.el, ref);
    matched.push(rec);
  }

  if (matched.length === 0) {
    return {
      success: false,
      url: location.href,
      title: document.title,
      error: `No interactive element on this page matched "${payload.text}".`,
    };
  }

  const firstEl = elementMap.get(matched[0].ref);
  if (firstEl) {
    firstEl.scrollIntoView({ block: "center", behavior: "instant" });
    highlightElement(firstEl);
  }

  return {
    success: true,
    url: location.href,
    title: document.title,
    elements: matched,
    message: `Found ${matched.length} matching interactive element(s) for "${payload.text}".`,
  };
}

function handlePressKey(payload: BrowserPressKeyPayload): BrowserResultPayload {
  const key = payload.key.trim();
  if (!key) {
    return { success: false, error: "key cannot be empty" };
  }
  const active = (document.activeElement as HTMLElement | null) || document.body;
  const keyCodeMap: Record<string, { code: string; keyCode: number }> = {
    Escape: { code: "Escape", keyCode: 27 },
    Enter: { code: "Enter", keyCode: 13 },
    Tab: { code: "Tab", keyCode: 9 },
    ArrowDown: { code: "ArrowDown", keyCode: 40 },
    ArrowUp: { code: "ArrowUp", keyCode: 38 },
    "/": { code: "Slash", keyCode: 191 },
  };
  const info = keyCodeMap[key] ?? { code: key, keyCode: key.length === 1 ? key.charCodeAt(0) : 0 };
  const init: KeyboardEventInit = {
    key,
    code: info.code,
    keyCode: info.keyCode,
    which: info.keyCode,
    bubbles: true,
    cancelable: true,
  };
  const notCanceled = active.dispatchEvent(new KeyboardEvent("keydown", init));
  active.dispatchEvent(new KeyboardEvent("keypress", init));
  active.dispatchEvent(new KeyboardEvent("keyup", init));
  if (
    key === "Enter" &&
    notCanceled &&
    (active instanceof HTMLInputElement || active instanceof HTMLTextAreaElement) &&
    active.form
  ) {
    if (typeof active.form.requestSubmit === "function") {
      active.form.requestSubmit();
    } else {
      active.form.submit();
    }
  }
  if (key === "Escape" && active instanceof HTMLElement && active !== document.body) {
    active.blur();
  }
  return {
    success: true,
    url: location.href,
    title: document.title,
    message: `Pressed key ${key}.`,
  };
}

function handleScroll(payload: BrowserScrollPayload): BrowserResultPayload {
  const step = Math.round((window.innerHeight || 800) * 0.75);
  switch (payload.direction) {
    case "down":
      window.scrollBy({ top: step, behavior: "smooth" });
      break;
    case "up":
      window.scrollBy({ top: -step, behavior: "smooth" });
      break;
    case "top":
      window.scrollTo({ top: 0, behavior: "smooth" });
      break;
    case "bottom":
      window.scrollTo({
        top: document.documentElement.scrollHeight,
        behavior: "smooth",
      });
      break;
  }

  return {
    success: true,
    url: location.href,
    title: document.title,
    message: `Scrolled ${payload.direction}.`,
  };
}

if (!globals.__copilotContentInstalled) {
  globals.__copilotContentInstalled = true;
  chrome.runtime.onMessage.addListener(
    (msg: ContentAction, _sender, sendResponse) => {
      if (!msg || typeof msg.action !== "string") {
        return false;
      }
      try {
        switch (msg.action) {
          case "get_page_content":
            sendResponse(handleGetPageContent(msg.payload));
            break;
          case "get_elements":
            sendResponse(handleGetElements());
            break;
          case "click":
            sendResponse(handleClick(msg.payload));
            break;
          case "click_text":
            sendResponse(handleClickText(msg.payload));
            break;
          case "type":
            sendResponse(handleType(msg.payload));
            break;
          case "scroll":
            sendResponse(handleScroll(msg.payload));
            break;
          case "scroll_to_text":
            sendResponse(handleScrollToText(msg.payload));
            break;
          case "find_elements":
            sendResponse(handleFindElements(msg.payload));
            break;
          case "press_key":
            sendResponse(handlePressKey(msg.payload));
            break;
          case "show_marks":
            sendResponse(handleShowMarks());
            break;
          case "clear_marks":
            sendResponse(handleClearMarks());
            break;
          default:
            sendResponse({
              success: false,
              error: "Unknown content action.",
            } satisfies BrowserResultPayload);
        }
      } catch (err) {
        sendResponse({
          success: false,
          error: err instanceof Error ? err.message : "Content script error.",
        } satisfies BrowserResultPayload);
      }
      return false;
    }
  );
}
