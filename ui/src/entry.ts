import "./index.css";
import { reloadOnPreloadError } from "@/preloadErrorReload";
import * as messages from "@localizations/messages.js";

reloadOnPreloadError();

const { ready } = messages as { ready?: Promise<void> };

void Promise.resolve(ready).then(() => import("./main"));
