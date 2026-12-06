import type {
  BrowserResultPayload,
  BrowserSwitchTabPayload,
  TabInfo,
} from "../messaging/protocol";

export async function runGetCurrentTab(): Promise<BrowserResultPayload> {
  const [activeTab] = await chrome.tabs.query({
    active: true,
    currentWindow: true,
  });
  if (!activeTab) {
    return {
      success: false,
      error: "No active tab found.",
    };
  }
  return {
    success: true,
    url: activeTab.url ?? "",
    title: activeTab.title ?? "",
    tab_id: activeTab.id,
  };
}

export async function runListTabs(): Promise<BrowserResultPayload> {
  const tabs = await chrome.tabs.query({ currentWindow: true });
  const mapped: TabInfo[] = tabs
    .filter((t) => t.id !== undefined)
    .map((t) => ({
      tab_id: t.id!,
      title: t.title ?? "",
      url: t.url ?? "",
      active: Boolean(t.active),
    }));
  return {
    success: true,
    tabs: mapped,
  };
}

export async function runSwitchTab(
  payload: BrowserSwitchTabPayload
): Promise<BrowserResultPayload> {
  if (!payload?.tab_id || payload.tab_id <= 0) {
    return {
      success: false,
      error: "Valid tab_id is required.",
    };
  }
  const tab = await chrome.tabs.update(payload.tab_id, { active: true });
  if (tab?.windowId !== undefined) {
    await chrome.windows.update(tab.windowId, { focused: true }).catch(() => {});
  }
  return {
    success: true,
    tab_id: tab?.id ?? payload.tab_id,
    url: tab?.url ?? "",
    title: tab?.title ?? "",
    message: `Switched to tab ${payload.tab_id}.`,
  };
}

export async function runNewTab(): Promise<BrowserResultPayload> {
  const tab = await chrome.tabs.create({ active: true });
  return {
    success: true,
    tab_id: tab.id,
    url: tab.pendingUrl ?? tab.url ?? "chrome://newtab/",
    title: tab.title ?? "New Tab",
    message: "Opened a new tab.",
  };
}

export async function runGoBack(): Promise<BrowserResultPayload> {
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
  await chrome.tabs.goBack(activeTab.id);
  await new Promise((r) => setTimeout(r, 400));
  const refreshed = await chrome.tabs.get(activeTab.id).catch(() => undefined);
  return {
    success: true,
    tab_id: activeTab.id,
    url: refreshed?.url ?? "",
    title: refreshed?.title ?? "",
    message: "Navigated back.",
  };
}
