import { createContext } from "react";

export const CaseContext = createContext<{ entry: string; only: string | null }>({
  entry: "",
  only: null,
});

export const FlowContext = createContext(false);
