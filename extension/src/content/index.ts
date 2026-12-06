import type {
  BrowserClickPayload,
  BrowserGetPageContentPayload,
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
const MAX_ELEMENTS = 55;
const MAX_HEADINGS = 15;
const MAX_CARDS = 10;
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
  | { action: "scroll_to_text"; payload: BrowserTextTargetPayload };

interface CopilotContentGlobals {
  __copilotContentInstalled?: boolean;
  __copilotElementMap?: Map<string, Element>;
}

const globals = globalThis as unknown as CopilotContentGlobals;
if (!globals.__copilotElementMap) {
  globals.__copilotElementMap = new Map<string, Element>();
}
const elementMap = globals.__copilotElementMap;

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

function extractFullReadableText(): string {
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

function queryVisibleInteractive(): Element[] {
  const selector =
    'a[href], button, input:not([type="hidden"]), textarea, select, [role="button"], [role="link"], [role="menuitem"], [role="textbox"], [role="searchbox"], summary';
  return Array.from(document.querySelectorAll(selector)).filter((el) =>
    isElementVisible(el)
  );
}

function buildElementSnapshot(): {
  elements: PageElement[];
  cards: PageCard[];
} {
  elementMap.clear();
  const domToRef = new WeakMap<Element, string>();
  const candidates = queryVisibleInteractive();

  const vh = window.innerHeight || 800;
  candidates.sort((a, b) => {
    const aOverlay = isInOpenOverlay(a);
    const bOverlay = isInOpenOverlay(b);
    if (aOverlay !== bOverlay) {
      return aOverlay ? -1 : 1;
    }
    const ra = a.getBoundingClientRect();
    const rb = b.getBoundingClientRect();
    const aInView = ra.bottom >= 0 && ra.top <= vh + 200;
    const bInView = rb.bottom >= 0 && rb.top <= vh + 200;
    if (aInView !== bInView) {
      return aInView ? -1 : 1;
    }
    return ra.top - rb.top;
  });

  const indexed: PageElement[] = [];
  let counter = 1;

  const registerElement = (el: Element): string | null => {
    const existing = domToRef.get(el);
    if (existing) return existing;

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

    const ref = `e${counter++}`;
    elementMap.set(ref, el);
    domToRef.set(el, ref);
    indexed.push({
      ref,
      tag,
      type: inputType,
      region: getElementRegion(el),
      label: label || `(${tag})`,
      hints: getElementHints(el),
      href: resolvedHref && resolvedHref.length <= 140 ? resolvedHref : undefined,
      value: valuePreview,
    });
    return ref;
  };

  for (const el of candidates) {
    if (indexed.length >= MAX_ELEMENTS) {
      break;
    }
    registerElement(el);
  }

  const cards = extractResultCards(registerElement);
  return { elements: indexed, cards };
}

function extractResultCards(
  registerElement: (el: Element) => string | null
): PageCard[] {
  const cardSelector = [
    "ytd-video-renderer",
    "ytd-rich-item-renderer",
    "[data-testid='results-list'] > div",
    ".search-list > li",
    ".Box-row",
    "div[role='article']",
    "article",
  ].join(", ");

  const containers = Array.from(document.querySelectorAll(cardSelector)).filter(
    (c) => isElementVisible(c) && !isInOpenOverlay(c)
  );

  const cards: PageCard[] = [];
  const seenRefs = new Set<string>();

  for (const card of containers) {
    if (cards.length >= MAX_CARDS) break;

    const primaryLink =
      card.querySelector("a#video-title") ||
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

function clickDOMElement(el: Element, refOrQuery: string): BrowserResultPayload {
  el.scrollIntoView({ block: "center", behavior: "instant" });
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

function handleType(payload: BrowserTypePayload): BrowserResultPayload {
  const el = elementMap.get(payload.element_ref);
  if (!el || !el.isConnected) {
    return {
      success: false,
      error: `Element ${payload.element_ref} is no longer on the page; call get_page_content again.`,
    };
  }

  el.scrollIntoView({ block: "center", behavior: "instant" });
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
      if (notCanceled && el.form) {
        if (typeof el.form.requestSubmit === "function") {
          el.form.requestSubmit();
        } else {
          el.form.submit();
        }
      }
    }
  } else if (el instanceof HTMLElement && el.isContentEditable) {
    el.textContent = payload.text;
    el.dispatchEvent(new Event("input", { bubbles: true }));
  } else {
    return {
      success: false,
      error: `Element ${payload.element_ref} is not a text input.`,
    };
  }

  return {
    success: true,
    url: location.href,
    title: document.title,
    message: `Typed into ${payload.element_ref}.`,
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
