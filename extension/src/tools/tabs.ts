import type {
  BrowserCloseTabPayload,
  BrowserResultPayload,
  BrowserSwitchTabPayload,
  TabInfo,
} from "../messaging/protocol";

async function findActiveTab(): Promise<chrome.tabs.Tab | undefined> {
  let [activeTab] = await chrome.tabs.query({
    active: true,
    lastFocusedWindow: true,
  });
  if (!activeTab?.id) {
    [activeTab] = await chrome.tabs.query({ active: true });
  }
  return activeTab;
}

export async function runGetCurrentTab(): Promise<BrowserResultPayload> {
  const activeTab = await findActiveTab();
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
  let tabs = await chrome.tabs.query({ lastFocusedWindow: true });
  if (tabs.length === 0) {
    tabs = await chrome.tabs.query({});
  }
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

export async function runCloseTab(
  payload?: BrowserCloseTabPayload
): Promise<BrowserResultPayload> {
  let targetId = payload?.tab_id;
  if (!targetId || targetId <= 0) {
    const active = await findActiveTab();
    targetId = active?.id;
  }
  if (!targetId) {
    return {
      success: false,
      error: "No active browser tab found to close.",
    };
  }
  await chrome.tabs.remove(targetId);
  await new Promise((r) => setTimeout(r, 150));
  const nextActive = await findActiveTab();
  return {
    success: true,
    tab_id: nextActive?.id,
    url: nextActive?.url ?? "",
    title: nextActive?.title ?? "",
    message: `Closed tab ${targetId}.`,
  };
}

export async function runGoBack(): Promise<BrowserResultPayload> {
  const activeTab = await findActiveTab();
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
