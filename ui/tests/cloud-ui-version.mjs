import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
const packageJson = new URL("../package.json", import.meta.url);

const source = readFileSync(new URL("../src/cloudVersion.ts", import.meta.url), "utf8").replace(
  'import semver from "semver";',
  `import { createRequire } from "node:module";\nconst semver = createRequire(${JSON.stringify(packageJson.href)})("semver");`,
);
const outputText = stripTypeScriptTypes(source);
const cloudVersionModule = `data:text/javascript;base64,${Buffer.from(outputText).toString("base64")}`;
const { selectCloudUiVersion, unversionedCloudPath, versionedCloudPath } = await import(
  cloudVersionModule
);

const floor = "0.5.0";
const pathFor = (pathname, deviceVersion) =>
  versionedCloudPath(pathname, selectCloudUiVersion(deviceVersion, floor));

assert.equal(
  pathFor("/v/0.5.10/devices/abc/settings/mouse", "0.5.11"),
  "/v/0.5.11/devices/abc/settings/mouse",
  "a bookmark of the old version goes to the device's version and keeps the page",
);
assert.equal(pathFor("/v/0.5.11/devices/abc", "0.5.10"), "/v/0.5.10/devices/abc", "rollback");
assert.equal(pathFor("/devices/abc", "0.5.11"), "/v/0.5.11/devices/abc", "unversioned address");
assert.equal(pathFor("/v/0.5.10", "0.5.11"), "/v/0.5.11/", "version without a page");
assert.equal(pathFor("/v/0.5.11/devices/abc", "0.5.11"), null, "matching version stays");
assert.equal(
  pathFor("/v/0.5.11-dev202612032331/devices/abc", "0.5.11"),
  "/v/0.5.11/devices/abc",
  "a prerelease address is a different version",
);
assert.equal(
  pathFor("/v/0.5.11/devices/abc", "0.5.11-mini"),
  "/v/0.5.11-mini/devices/abc",
  "a Mini gets its own bundle",
);

assert.equal(
  pathFor("/v/0.5.10/devices/abc", "../../devices-mini"),
  "/v/0.5.0/devices/abc",
  "a version with path syntax gets the floor bundle",
);

for (const deviceVersion of ["0.5.11", "0.4.8", "not-a-version", "0.5.11-mini"]) {
  const moved = pathFor("/v/0.5.10/devices/abc", deviceVersion);
  assert.equal(pathFor(moved, deviceVersion), null, `${deviceVersion}: the new address stays`);
}

const unversionedAddress = page => new URL(unversionedCloudPath(page), "https://cloud.test").href;

assert.equal(
  unversionedAddress("devices/abc/settings/mouse"),
  "https://cloud.test/devices/abc/settings/mouse",
  "an address with a version keeps the page",
);
assert.equal(unversionedAddress(""), "https://cloud.test/", "a version without a page");
for (const prefix of ["/", "//", "\\", "/\\", "\t/", "\n/", "\r\\", "/\t/", "\t\n\r//"]) {
  assert.equal(
    unversionedAddress(`${prefix}other.test/page`),
    "https://cloud.test/other.test/page",
    `${JSON.stringify(prefix)} before the page stays on the cloud address`,
  );
}

async function loadDeviceVersion({ versionedUi }) {
  const signalingSource = readFileSync(
    new URL("../src/webrtc/signaling/deviceVersion.ts", import.meta.url),
    "utf8",
  )
    .replace(
      '"@/ui.config"',
      `"data:text/javascript,export const CLOUD_BACKWARDS_COMPATIBLE_VERSION='${floor}';export const CLOUD_ENABLE_VERSIONED_UI=${versionedUi};"`,
    )
    .replace('"@/cloudVersion"', JSON.stringify(cloudVersionModule))
    .replace('"@/main"', '"data:text/javascript,export const isOnDevice=false;"');
  return import(
    `data:text/javascript;base64,${Buffer.from(stripTypeScriptTypes(signalingSource)).toString(
      "base64",
    )}`
  );
}
const { leaveForDeviceVersion } = await loadDeviceVersion({ versionedUi: true });

async function cloudTab(
  pathname,
  deviceVersion,
  publishedVersions,
  { closedMeanwhile = false, pageMeanwhile, leave = leaveForDeviceVersion } = {},
) {
  const asked = [];
  const replaced = [];
  globalThis.window = {
    location: {
      pathname,
      search: "?tab=1",
      hash: "#top",
      replace: url => replaced.push(url),
      reload: () => replaced.push("reload"),
    },
  };
  let current = true;
  globalThis.fetch = async url => {
    asked.push(url);
    if (publishedVersions === "unreachable") throw new Error("offline test network error");
    current = !closedMeanwhile;
    if (pageMeanwhile) globalThis.window.location.pathname = pageMeanwhile;
    return { ok: publishedVersions.some(version => url === `/v/${version}/`) };
  };
  const leaving = await leave(deviceVersion, () => current);
  return { leaving, asked, replaced };
}

assert.deepEqual(
  await cloudTab("/v/0.5.10/devices/abc/settings", "0.5.11", ["0.5.10", "0.5.11"]),
  { leaving: true, asked: ["/v/0.5.11/"], replaced: ["/v/0.5.11/devices/abc/settings?tab=1#top"] },
  "a tab on the old version moves to the device's version",
);
assert.deepEqual(
  await cloudTab("/devices/abc", "0.5.12-dev209901010000", ["0.5.11"]),
  { leaving: false, asked: ["/v/0.5.12-dev209901010000/"], replaced: [] },
  "a device whose version has no published UI keeps the UI that is open",
);
assert.deepEqual(
  await cloudTab("/v/0.5.11/devices/abc", "0.5.11", ["0.5.11"]),
  { leaving: false, asked: [], replaced: [] },
  "a tab on the device's version stays",
);
assert.deepEqual(
  await cloudTab("/v/0.5.10/devices/abc", null, ["0.5.10"]),
  { leaving: false, asked: [], replaced: [] },
  "a device that reports no version keeps the UI that is open",
);
assert.deepEqual(
  await cloudTab("/v/0.5.10/devices/abc", "0.5.11", ["0.5.11"], { closedMeanwhile: true }),
  { leaving: false, asked: ["/v/0.5.11/"], replaced: [] },
  "an answer for a connection that has closed does not move the tab",
);
assert.deepEqual(
  await cloudTab("/v/0.5.10/devices/abc/settings", "0.5.11", ["0.5.11"], {
    pageMeanwhile: "/v/0.5.10/devices/abc/settings/mouse",
  }),
  {
    leaving: true,
    asked: ["/v/0.5.11/"],
    replaced: ["/v/0.5.11/devices/abc/settings/mouse?tab=1#top"],
  },
  "the tab moves to the page that is open when the answer arrives",
);
assert.deepEqual(
  await cloudTab("/v/0.5.10/devices/abc", "0.5.11", "unreachable"),
  { leaving: false, asked: ["/v/0.5.11/"], replaced: [] },
  "a failed request keeps the UI that is open",
);

const abortSignalTimeout = AbortSignal.timeout;
AbortSignal.timeout = undefined;
try {
  assert.deepEqual(
    await cloudTab("/v/0.5.10/devices/abc", "0.5.11", ["0.5.11"]),
    { leaving: false, asked: [], replaced: [] },
    "a browser that cannot start the request keeps the UI that is open",
  );
} finally {
  AbortSignal.timeout = abortSignalTimeout;
}

const unversioned = await loadDeviceVersion({ versionedUi: false });
for (const deviceVersion of ["0.5.10", "0.5.11"]) {
  assert.deepEqual(
    await cloudTab("/devices/abc", deviceVersion, [], { leave: unversioned.leaveForDeviceVersion }),
    { leaving: false, asked: [], replaced: [] },
    `${deviceVersion}: a cloud without versioned UI keeps the page for each device`,
  );
}

console.log("PASS cloud UI version");
