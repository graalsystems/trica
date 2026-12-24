import { createContext, useContext, useEffect, useState } from "react";
import { loadUiConfig, type DeskUi, type UiConfig } from "./oidc";

/** The server's start-up settings for the page; null while loading. A failed load is "no single sign-on". */
export function useUiConfig(): UiConfig | null {
  const [cfg, setCfg] = useState<UiConfig | null>(null);
  useEffect(() => {
    const ctl = new AbortController();
    void loadUiConfig(ctl.signal).then((c) => {
      if (!ctl.signal.aborted) setCfg(c);
    });
    return () => ctl.abort();
  }, []);
  return cfg;
}

/** The settings AuthGate loaded, for the pages behind it. */
export const UiConfigContext = createContext<UiConfig | null>(null);

/** What the server says of the service desk; null when it has none, or not yet known. */
export function useDeskUi(): DeskUi | null {
  return useContext(UiConfigContext)?.desk ?? null;
}
