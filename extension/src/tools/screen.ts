import type {
  BrowserInspectScreenPayload,
  BrowserResultPayload,
} from "../messaging/protocol";
import { isAllowedHttpUrl } from "./navigate";
import { sendToTab } from "./page";

export async function runInspectScreen(
  payload?: BrowserInspectScreenPayload
): Promise<BrowserResultPayload> {
  let [activeTab] = await chrome.tabs.query({
    active: true,
    lastFocusedWindow: true,
  });
  if (!activeTab?.id) {
    [activeTab] = await chrome.tabs.query({ active: true });
  }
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
      error: `Cannot capture restricted page (${url || "unknown"}). Navigate to an http/https webpage first.`,
    };
  }

  const annotate = payload?.annotate !== false;
  let elementsSnapshot: BrowserResultPayload | undefined;

  try {
    if (annotate) {
      elementsSnapshot = await sendToTab(activeTab.id, { action: "show_marks" }).catch(
        () => undefined
      );
      await new Promise((r) => setTimeout(r, 60));
    }

    const dataUrl = await chrome.tabs.captureVisibleTab(activeTab.windowId, {
      format: "jpeg",
      quality: 70,
    });
    const base64 = dataUrl.replace(/^data:image\/\w+;base64,/, "");

    return {
      success: true,
      url,
      title: activeTab.title ?? "",
      tab_id: activeTab.id,
      elements: elementsSnapshot?.elements,
      image_base64: base64,
    };
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    console.warn("[Maestro] inspect_screen failed:", message);
    return {
      success: false,
      error: `Screen capture failed: ${message}`,
    };
  } finally {
    if (annotate) {
      await sendToTab(activeTab.id, { action: "clear_marks" }).catch(() => {});
    }
  }
}
