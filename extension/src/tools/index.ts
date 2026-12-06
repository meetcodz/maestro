import type {
  BrowserClickPayload,
  BrowserGetPageContentPayload,
  BrowserNavigatePayload,
  BrowserResultPayload,
  BrowserScrollPayload,
  BrowserSearchPayload,
  BrowserSwitchTabPayload,
  BrowserTextTargetPayload,
  BrowserTypePayload,
  Envelope,
} from "../messaging/protocol";
import { runNavigate } from "./navigate";
import { runOnActivePage } from "./page";
import { runSearch } from "./search";
import {
  runGetCurrentTab,
  runGoBack,
  runListTabs,
  runNewTab,
  runSwitchTab,
} from "./tabs";

export async function executeBrowserCommand(
  envelope: Envelope
): Promise<BrowserResultPayload> {
  try {
    switch (envelope.type) {
      case "browser.navigate":
        return await runNavigate(envelope.payload as BrowserNavigatePayload);
      case "browser.search":
        return await runSearch(envelope.payload as BrowserSearchPayload);
      case "browser.get_current_tab":
        return await runGetCurrentTab();
      case "browser.get_page_content":
        return await runOnActivePage({
          action: "get_page_content",
          payload: envelope.payload as BrowserGetPageContentPayload | undefined,
        });
      case "browser.click":
        return await runOnActivePage(
          { action: "click", payload: envelope.payload as BrowserClickPayload },
          350
        );
      case "browser.click_text":
        return await runOnActivePage(
          {
            action: "click_text",
            payload: envelope.payload as BrowserTextTargetPayload,
          },
          350
        );
      case "browser.type": {
        const typePayload = envelope.payload as BrowserTypePayload;
        return await runOnActivePage(
          { action: "type", payload: typePayload },
          typePayload.press_enter ? 350 : 0
        );
      }
      case "browser.scroll":
        return await runOnActivePage({
          action: "scroll",
          payload: envelope.payload as BrowserScrollPayload,
        });
      case "browser.scroll_to_text":
        return await runOnActivePage(
          {
            action: "scroll_to_text",
            payload: envelope.payload as BrowserTextTargetPayload,
          },
          150
        );
      case "browser.list_tabs":
        return await runListTabs();
      case "browser.switch_tab":
        return await runSwitchTab(envelope.payload as BrowserSwitchTabPayload);
      case "browser.new_tab":
        return await runNewTab();
      case "browser.go_back":
        return await runGoBack();
      default:
        return {
          success: false,
          error: `Unsupported browser command: ${envelope.type}`,
        };
    }
  } catch (err) {
    return {
      success: false,
      error: err instanceof Error ? err.message : "Unknown browser tool error",
    };
  }
}
