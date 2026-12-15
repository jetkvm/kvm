import { test } from "@playwright/test";

import { pointerLockTests } from "./pointer-lock";

test.use({ channel: "chromium" });

pointerLockTests(false);
