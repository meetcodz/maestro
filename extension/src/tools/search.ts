import type {
  BrowserResultPayload,
  BrowserSearchPayload,
} from "../messaging/protocol";
import { runNavigate } from "./navigate";

export async function runSearch(
  payload: BrowserSearchPayload
): Promise<BrowserResultPayload> {
  const query = payload?.query?.trim();
  if (!query) {
    return {
      success: false,
      error: "Search query cannot be empty.",
    };
  }
  const searchUrl = `https://www.google.com/search?q=${encodeURIComponent(query)}`;
  return runNavigate({ url: searchUrl, new_tab: true });
}
