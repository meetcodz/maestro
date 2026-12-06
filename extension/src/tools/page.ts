import type { BrowserResultPayload } from "../messaging/protocol";
import { isAllowedHttpUrl } from "./navigate";

async function sendToTab(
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
  refreshElementsAfterMs = 0
): Promise<BrowserResultPayload> {
  const [activeTab] = await chrome.tabs.query({
    active: true,
    currentWindow: true,
  });
  if (!activeTab?.id) {
    return {
      success: false,
      error: "No active browser tab found.",
    };
  }
  const url = activeTab.url ?? "";
  if (!isAllowedHttpUrl(url)) {
    return {
      success: false,
      error: `Cannot read or interact with restricted page (${url || "unknown"}). Navigate to an http/https webpage first.`,
    };
  }

  const res = await sendToTab(activeTab.id, message);
  if (res.success && refreshElementsAfterMs > 0) {
    await new Promise((r) => setTimeout(r, refreshElementsAfterMs));
    let tab = await chrome.tabs.get(activeTab.id).catch(() => undefined);
    // Poll briefly for SPA/Turbo navigations (which change URL without tab.status === "loading").
    const deadline = Date.now() + 1000;
    while (tab && tab.url === url && tab.status !== "loading" && Date.now() < deadline) {
      await new Promise((r) => setTimeout(r, 200));
      tab = await chrome.tabs.get(activeTab.id).catch(() => undefined);
    }
    if (tab?.status === "loading") {
      await waitForNavigationIfLoading(activeTab.id);
      tab = await chrome.tabs.get(activeTab.id).catch(() => undefined);
    }
    if (tab && isAllowedHttpUrl(tab.url ?? "")) {
      const snapshot = await sendToTab(activeTab.id, { action: "get_elements" }).catch(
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
        res.message = `${res.message ?? "Completed."} Navigated to ${res.url} (${res.title || "loaded"}). If this completes the user's open/navigate request, stop calling tools and confirm in one short sentence without summarizing page sections unless asked.`;
      } else if (res.url === url && res.message?.startsWith("Clicked")) {
        res.message += " (URL unchanged; inspect updated elements for any opened menu or modal)";
      }
    }
  } else if (res.success) {
    res.tab_id = activeTab.id;
  }
  return res;
}
