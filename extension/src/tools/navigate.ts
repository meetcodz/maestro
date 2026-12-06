import type {
  BrowserNavigatePayload,
  BrowserResultPayload,
} from "../messaging/protocol";

export function isAllowedHttpUrl(raw: string): boolean {
  try {
    const parsed = new URL(raw);
    return parsed.protocol === "http:" || parsed.protocol === "https:";
  } catch {
    return false;
  }
}

function waitForTabComplete(tabId: number, timeoutMs = 2000): Promise<chrome.tabs.Tab | undefined> {
  return new Promise((resolve) => {
    let settled = false;
    const finish = (tab?: chrome.tabs.Tab) => {
      if (settled) return;
      settled = true;
      chrome.tabs.onUpdated.removeListener(onUpdated);
      clearTimeout(timer);
      resolve(tab);
    };

    const onUpdated = (
      updatedId: number,
      changeInfo: chrome.tabs.TabChangeInfo,
      tab: chrome.tabs.Tab
    ) => {
      if (updatedId === tabId && changeInfo.status === "complete") {
        finish(tab);
      }
    };

    chrome.tabs.onUpdated.addListener(onUpdated);
    const timer = setTimeout(() => finish(undefined), timeoutMs);
  });
}

export async function runNavigate(
  payload: BrowserNavigatePayload
): Promise<BrowserResultPayload> {
  if (!payload?.url || !isAllowedHttpUrl(payload.url)) {
    return {
      success: false,
      error: "Rejected non-http(s) navigation URL.",
    };
  }

  let tab: chrome.tabs.Tab | undefined;
  if (payload.new_tab) {
    tab = await chrome.tabs.create({ url: payload.url, active: true });
  } else {
    const [activeTab] = await chrome.tabs.query({
      active: true,
      currentWindow: true,
    });
    if (activeTab?.id !== undefined) {
      tab = await chrome.tabs.update(activeTab.id, { url: payload.url });
    } else {
      tab = await chrome.tabs.create({ url: payload.url, active: true });
    }
  }

  if (tab?.id !== undefined && tab.status !== "complete") {
    const completed = await waitForTabComplete(tab.id);
    if (completed) {
      tab = completed;
    }
  }

  const resolvedUrl = tab?.pendingUrl ?? tab?.url ?? payload.url;
  const resolvedTitle =
    tab?.status === "complete" && !tab?.pendingUrl ? tab?.title ?? "" : "";

  return {
    success: true,
    url: resolvedUrl,
    title: resolvedTitle,
    tab_id: tab?.id,
  };
}
