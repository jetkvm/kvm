import "./index.css";
import * as messages from "@localizations/messages.js";

const { ready } = messages as { ready?: Promise<void> };

void Promise.resolve(ready).then(() => import("./main"));
