import type { BrowserResultPayload } from "../messaging/protocol";
import { isAllowedHttpUrl } from "./navigate";

export async function sendToTab(
  tabId: number,
  message: unknown
): Promise<BrowserResultPayload> {
  try {
    const res = (await chrome.tabs.sendMessage(
      tabId,
      message
    )) as BrowserResultPayload | undefined;
    if (res) {
      return res;
    }
  } catch {
    // Content script may not be injected on an already-open tab yet.
  }

  await chrome.scripting.executeScript({
    target: { tabId },
    files: ["content.js"],
  });

  const retry = (await chrome.tabs.sendMessage(
    tabId,
    message
  )) as BrowserResultPayload | undefined;
  return (
    retry ?? {
      success: false,
      error: "No response from page content script.",
    }
  );
}

function waitForNavigationIfLoading(
  tabId: number,
  timeoutMs = 1800
): Promise<void> {
  return new Promise((resolve) => {
    let done = false;
    const finish = () => {
      if (done) return;
      done = true;
      chrome.tabs.onUpdated.removeListener(onUpdated);
      clearTimeout(timer);
      resolve();
    };
    const onUpdated = (id: number, changeInfo: chrome.tabs.TabChangeInfo) => {
      if (id === tabId && changeInfo.status === "complete") {
        finish();
      }
    };
    chrome.tabs.onUpdated.addListener(onUpdated);
    const timer = setTimeout(finish, timeoutMs);
  });
}

export async function runOnActivePage(
  message: unknown,
  refreshElementsAfterMs = 0,
  targetTabId?: number
): Promise<BrowserResultPayload> {
  let targetTab: chrome.tabs.Tab | undefined;
  if (targetTabId && targetTabId > 0) {
    targetTab = await chrome.tabs.get(targetTabId).catch(() => undefined);
    if (!targetTab?.id) {
      return {
        success: false,
        error: `Tab ${targetTabId} no longer exists.`,
      };
    }
  } else {
    const [activeTab] = await chrome.tabs.query({
      active: true,
      currentWindow: true,
    });
    targetTab = activeTab;
  }

  if (!targetTab?.id) {
    return {
      success: false,
      error: "No active browser tab found.",
    };
  }
  const tabId = targetTab.id;
  const url = targetTab.url ?? "";
  if (!isAllowedHttpUrl(url)) {
    return {
      success: false,
      error: `Cannot read or interact with restricted page (${url || "unknown"}). Navigate to an http/https webpage first.`,
    };
  }

  const res = await sendToTab(tabId, message);
  if (res.success && refreshElementsAfterMs > 0) {
    await new Promise((r) => setTimeout(r, refreshElementsAfterMs));
    let tab = await chrome.tabs.get(tabId).catch(() => undefined);
    // Link clicks (e.g. GitHub Turbo) may pushState after an async fetch; allow up to 2.5s when expected_url differs.
    const pollBudgetMs = res.expected_url && res.expected_url !== url ? 2500 : 900;
    const deadline = Date.now() + pollBudgetMs;
    while (tab && tab.url === url && tab.status !== "loading" && Date.now() < deadline) {
      await new Promise((r) => setTimeout(r, 150));
      tab = await chrome.tabs.get(tabId).catch(() => undefined);
    }
    if (tab?.status === "loading") {
      await waitForNavigationIfLoading(tabId, 3000);
      tab = await chrome.tabs.get(tabId).catch(() => undefined);
    } else if (tab && tab.url !== url) {
      // Allow SPA fragment/Turbo DOM swap to settle after URL updates.
      await new Promise((r) => setTimeout(r, 250));
    }
    if (tab && isAllowedHttpUrl(tab.url ?? "")) {
      if ((tab.url ?? "").includes("?compose=")) {
        await new Promise((r) => setTimeout(r, 250));
      }
      const snapshot = await sendToTab(tabId, { action: "get_elements" }).catch(
        () => undefined
      );
      res.url = tab.url ?? snapshot?.url ?? res.url;
      res.title = tab.title ?? snapshot?.title ?? res.title;
      res.tab_id = tab.id;
      if (snapshot?.success) {
        if (snapshot.elements) {
          res.elements = snapshot.elements;
        }
        if (snapshot.cards) {
          res.cards = snapshot.cards;
        }
        if (snapshot.headings) {
          res.headings = snapshot.headings;
        }
      }
      if (res.url && res.url !== url) {
        res.message = `${res.message ?? "Completed."} Navigated to ${res.url} (${res.title || "loaded"}).`;
      } else if (res.expected_url && res.expected_url !== url) {
        res.message = `${res.message ?? "Completed."} (URL is still ${url} instead of ${res.expected_url} — page has not navigated yet)`;
      } else if (res.url === url && res.message?.startsWith("Clicked")) {
        res.message += " (URL unchanged; inspect updated elements for any opened menu or modal)";
      }
    }
  } else if (res.success) {
    res.tab_id = tabId;
  }
  return res;
}
