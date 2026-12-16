import { KeyboardIcon } from "@solar-icons/react/bold/keyboard";
import { MicrophoneIcon } from "@solar-icons/react/bold/microphone";
import { ShieldCheckIcon } from "@solar-icons/react/bold/shield-check";
import { VideocameraIcon } from "@solar-icons/react/bold/videocamera";
import { type ComponentProps, useCallback, useEffect, useRef, useState } from "react";
import { Navigate, Outlet, useLoaderData, useNavigate, useOutletContext } from "react-router";
import type { LoaderFunction } from "react-router";

import api from "@/api";
import { DEVICE_API } from "@/ui.config";
import { cloudAdoptUrl } from "@/utils";
import { Button } from "@components/Button";
import { FeatureTiles } from "@components/FeatureTiles";
import { FlowPage } from "@components/FlowPage";
import { InlineError } from "@components/InlineError";
import InputField from "@components/InputField";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { CloudArt, NetbirdArt, TailnetArt } from "@components/LinkCardArt";
import LoadingSpinner from "@components/LoadingSpinner";
import { NetbirdLoginInstructions } from "@components/NetbirdLoginInstructions";
import {
  formatRetryAfter,
  TailscaleHttpsDialog,
  tailnetName,
  tailnetState,
} from "@components/TailscaleHttps";
import { ThemeSwitch } from "@components/ThemeSwitch";
import UpdatingStatusCard from "@components/UpdatingStatusCard";
import { type NetworkSettings, type NetworkState, useRTCStore } from "@hooks/stores";
import { useDeviceUpdate } from "@hooks/useDeviceUpdate";
import { type JsonRpcRequest, type JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { defaultNetbirdServerURL, useNetbirdStatus } from "@hooks/useNetbirdStatus";
import usePhoneLayout from "@hooks/usePhoneLayout";
import { useTailscaleStatus } from "@hooks/useTailscaleStatus";
import { m } from "@localizations/messages.js";

import type { CloudState } from "./adopt";
import type { TLSState } from "./devices.$id.settings.access._index";
import type { DeviceStatus } from "./welcome-local";

type LinkState = "connecting" | "open" | "failed";

interface WelcomeContext {
  sku: string;
  update: ReturnType<typeof useDeviceUpdate>;
  link: LinkState;
}

function Page(props: ComponentProps<typeof FlowPage>) {
  return <FlowPage action={<ThemeSwitch />} {...props} />;
}

function Waiting({ link }: { link: "connecting" | "failed" }) {
  const navigate = useNavigate();
  if (link === "connecting") {
    return (
      <div className="flex items-center gap-x-2.5 text-sm leading-5 text-ink-muted">
        <LoadingSpinner className="size-4 text-accent-ink" />
        {m.welcome_connecting()}
      </div>
    );
  }
  return (
    <>
      <p className="text-[15px] leading-6 text-pretty text-ink-muted">
        {m.welcome_connection_failed()}
      </p>
      <Button
        size="LG"
        theme="primary"
        fullWidth
        textAlign="center"
        text={m.continue()}
        onClick={() => navigate("/")}
      />
    </>
  );
}

const step = (current: number) => ({ current, total: 4 });

function useEstimatedProgress(running: boolean, done: boolean) {
  const [progress, setProgress] = useState(0);
  useEffect(() => {
    if (!running) return;
    const started = performance.now();
    const timer = window.setInterval(() => {
      const seconds = (performance.now() - started) / 1000;
      setProgress(92 * (1 - Math.exp(-seconds / 14)));
    }, 500);
    return () => window.clearInterval(timer);
  }, [running]);
  return done ? 100 : progress;
}

const errorText = (resp: JsonRpcResponse) =>
  "error" in resp
    ? typeof resp.error.data === "string" && resp.error.data
      ? resp.error.data
      : resp.error.message
    : null;

const loader: LoaderFunction = async () =>
  api.GET(`${DEVICE_API}/device/status`).then(res => res.json() as Promise<DeviceStatus>);

const lostStates: (RTCPeerConnectionState | null)[] = ["failed", "closed", "disconnected"];

export default function WelcomeStepsRoute() {
  const { sku } = useLoaderData() as DeviceStatus;
  const { setupPeerConnection } = useOutletContext<{ setupPeerConnection: () => Promise<void> }>();
  const update = useDeviceUpdate(true);
  const open = useRTCStore(state => state.rpcDataChannel !== null);
  const lost = useRTCStore(state => lostStates.includes(state.peerConnectionState)) && !open;
  const [late, setLate] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const retries = useRef(0);

  useEffect(() => {
    if (open) {
      retries.current = 0;
      return;
    }
    const timer = window.setTimeout(() => setLate(true), 10000);
    return () => {
      window.clearTimeout(timer);
      setLate(false);
    };
  }, [open, attempt]);

  useEffect(() => {
    if (!lost) return;
    const reconnect = () => {
      if (document.visibilityState !== "visible" || retries.current >= 3) return;
      retries.current += 1;
      setAttempt(count => count + 1);
      void setupPeerConnection();
    };
    const returned = () => {
      retries.current = 0;
      reconnect();
    };
    const timer = window.setTimeout(reconnect, 500);
    document.addEventListener("visibilitychange", returned);
    return () => {
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", returned);
    };
  }, [lost, setupPeerConnection]);

  const link: LinkState = open ? "open" : late ? "failed" : "connecting";

  return <Outlet context={{ sku: sku ?? "jetkvm", update, link } satisfies WelcomeContext} />;
}

WelcomeStepsRoute.loader = loader;

const hostnamePattern = /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/i;
const validHostname = (name: string) => hostnamePattern.test(name) && name.slice(2, 4) !== "--";

export function WelcomeNameRoute() {
  const { sku, link } = useOutletContext<WelcomeContext>();
  const navigate = useNavigate();
  const isPhone = usePhoneLayout();
  const { send } = useJsonRpc();
  const [settings, setSettings] = useState<NetworkSettings | null>(null);
  const [current, setCurrent] = useState("");
  const [name, setName] = useState("");
  const [invalid, setInvalid] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const pending = useRef<string | null>(null);

  const load = useCallback(() => {
    setError(null);
    void send("getNetworkSettings", {}, resp => {
      if ("error" in resp) {
        setError(errorText(resp));
        return;
      }
      const loaded = resp.result as NetworkSettings;
      const show = (hostname: string) => {
        setCurrent(hostname);
        setName(hostname);
        setSettings(loaded);
      };
      if (loaded.hostname) {
        show(loaded.hostname);
        return;
      }
      void send("getNetworkState", {}, state => {
        if ("error" in state) setError(errorText(state));
        else show((state.result as NetworkState).hostname ?? "");
      });
    });
  }, [send]);

  useEffect(() => {
    if (link === "open" && !settings) load();
  }, [link, settings, load]);

  useEffect(() => {
    if (link !== "open") {
      setSaving(false);
      return;
    }
    const wanted = pending.current;
    if (wanted === null) return;
    pending.current = null;
    void send("getNetworkSettings", {}, resp => {
      if (!("error" in resp) && (resp.result as NetworkSettings).hostname === wanted)
        navigate("/welcome/remote");
    });
  }, [link, send, navigate]);

  const save = () => {
    const hostname = name.trim();
    if (hostname === current) {
      navigate("/welcome/remote");
      return;
    }
    if (!validHostname(hostname)) {
      setInvalid(true);
      return;
    }
    setSaving(true);
    setError(null);
    const stop = (failure?: string | null) => {
      pending.current = null;
      setSaving(false);
      if (failure) setError(m.welcome_name_failed({ error: failure }));
    };
    const sent = (ok: boolean) => {
      if (!ok) stop();
    };
    void send("getNetworkSettings", {}, latest => {
      if ("error" in latest) {
        stop(errorText(latest));
        return;
      }
      pending.current = hostname;
      const next = { ...(latest.result as NetworkSettings), hostname };
      void send("setNetworkSettings", { settings: next }, resp => {
        const failure = errorText(resp);
        if (failure) {
          stop(failure);
          return;
        }
        pending.current = null;
        navigate("/welcome/remote");
      }).then(sent);
    }).then(sent);
  };

  return (
    <Page
      title={m.welcome_name_title()}
      description={m.welcome_name_description()}
      step={step(1)}
      sku={sku}
    >
      {link !== "open" ? (
        <Waiting link={link} />
      ) : settings ? (
        <form
          className="space-y-4"
          onSubmit={event => {
            event.preventDefault();
            save();
          }}
        >
          <InputField
            size="LG"
            aria-label={m.network_hostname_title()}
            value={name}
            onChange={event => {
              setName(event.target.value);
              setInvalid(false);
            }}
            autoFocus={!isPhone}
            autoComplete="off"
            autoCapitalize="none"
            autoCorrect="off"
            spellCheck={false}
            data-1p-ignore
            error={invalid ? m.welcome_name_invalid() : null}
          />
          {error && <InlineError text={error} />}
          <div className="flex flex-col items-center gap-2">
            <Button
              size="LG"
              theme="primary"
              fullWidth
              textAlign="center"
              type="submit"
              text={m.continue()}
              loading={saving}
              disabled={!name.trim()}
            />
            <Button
              size="SM"
              theme="subtle"
              text={m.welcome_name_later()}
              disabled={saving}
              onClick={() => navigate("/welcome/remote")}
            />
          </div>
        </form>
      ) : error ? (
        <InlineError text={error} onRetry={load} />
      ) : (
        <LoadingSpinner className="size-5 text-accent-ink" />
      )}
    </Page>
  );
}

export function WelcomeRemoteRoute() {
  const { sku, link } = useOutletContext<WelcomeContext>();
  const navigate = useNavigate();
  const isPhone = usePhoneLayout();
  const { status, refresh, send } = useTailscaleStatus();
  const { status: netbird, refresh: refreshNetbird } = useNetbirdStatus();
  const [cloud, setCloud] = useState<CloudState | null>(null);
  const [deviceId, setDeviceId] = useState("");
  const [connecting, setConnecting] = useState(false);
  const [startingNetbird, setStartingNetbird] = useState(false);
  const [netbirdError, setNetbirdError] = useState<string | null>(null);
  const [adopting, setAdopting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const loginTab = useRef<Window | null>(null);

  const refreshCloud = useCallback(() => {
    void send("getCloudState", {}, resp => {
      if (!("error" in resp)) setCloud(resp.result as CloudState);
    });
  }, [send]);

  useEffect(() => {
    refreshCloud();
    void send("getDeviceID", {}, resp => {
      if (!("error" in resp)) setDeviceId(resp.result as string);
    });
  }, [refreshCloud, send]);

  useEffect(() => {
    const onFocus = () => {
      refresh();
      refreshCloud();
    };
    window.addEventListener("focus", onFocus);
    return () => window.removeEventListener("focus", onFocus);
  }, [refresh, refreshCloud]);

  const authURL = status?.authURL;
  useEffect(() => {
    const tab = loginTab.current;
    if (!authURL || !tab) return;
    loginTab.current = null;
    if (!tab.closed) tab.location.href = authURL;
  }, [authURL]);

  useEffect(() => setStartingNetbird(false), [send]);

  useEffect(() => {
    if (netbird?.state === "connected" || netbird?.loginURL) setNetbirdError(null);
  }, [netbird]);

  const connectTailscale = () => {
    const tab = window.open("", "_blank");
    if (tab) tab.opener = null;
    loginTab.current = tab;
    setConnecting(true);
    setError(null);

    const done = (resp: JsonRpcResponse) => {
      setConnecting(false);
      const failure = errorText(resp);
      if (failure) {
        setError(failure);
        loginTab.current?.close();
        loginTab.current = null;
      }
      refresh();
    };
    const login = () => void send("loginTailscale", { authKey: "" }, done);

    if (status?.enabled) login();
    else {
      void send("setTailscaleEnabled", { enabled: true }, resp => {
        if ("error" in resp) done(resp);
        else login();
      });
    }
  };

  const connectNetbird = () => {
    if (!netbird) return;
    setStartingNetbird(true);
    setNetbirdError(null);
    const done = (resp: JsonRpcResponse) => {
      setStartingNetbird(false);
      setNetbirdError(errorText(resp));
      refreshNetbird();
    };
    // Enabling can resume a saved connection. Only request login on a separate click.
    const request = netbird.enabled
      ? send("loginNetbird", { setupKey: "" }, done)
      : send("setNetbirdEnabled", { enabled: true }, done);
    void request.then(sent => {
      if (!sent) setStartingNetbird(false);
    });
  };

  const adoptCloud = () => {
    if (!cloud) return;
    const tab = window.open("", "_blank");
    if (tab) tab.opener = null;
    setAdopting(true);
    setError(null);

    void send("startCloudAdoption", {}, resp => {
      setAdopting(false);
      if ("error" in resp) {
        setError(errorText(resp));
        tab?.close();
        return;
      }
      const url = cloudAdoptUrl(cloud.appUrl, deviceId, resp.result as string);
      if (tab && !tab.closed) tab.location.href = url;
      else window.location.href = url;
    });
  };

  const tailscaleOn = Boolean(status?.running && status.self);
  const netbirdOn = netbird?.state === "connected";
  const cloudOn = Boolean(cloud?.connected);

  const showTailscale = status?.installed && (status.builtin || tailscaleOn);
  const tailscaleCard = () => {
    if (!showTailscale) return null;
    const card = { title: m.tailscale_title(), art: !isPhone && <TailnetArt /> };
    if (tailscaleOn) return <LinkCard {...card} description={tailnetName(status)} state="done" />;
    if (status.backendState === "NeedsMachineAuth")
      return (
        <LinkCard {...card} description={m.welcome_remote_tailscale_approval()} state="waiting" />
      );
    if (authURL)
      return (
        <LinkCard
          {...card}
          title={m.tailscale_login_title()}
          description={m.welcome_remote_tailscale_waiting()}
          href={authURL}
        />
      );
    return (
      <LinkCard
        {...card}
        description={m.welcome_remote_tailscale()}
        onClick={connectTailscale}
        loading={connecting}
        testId="welcome-tailscale"
      />
    );
  };

  const netbirdCard = () => {
    if (!netbird) return null;
    const card = { title: m.netbird_title(), art: !isPhone && <NetbirdArt /> };
    if (netbirdOn)
      return (
        <LinkCard
          {...card}
          description={
            <span className="wrap-anywhere">
              {netbird.dnsName || netbird.ipv4 || netbird.ipv6 || m.netbird_connected()}
            </span>
          }
          state="done"
        />
      );
    if (netbird.loginURL)
      return (
        <LinkCard
          title={m.netbird_login_title()}
          description={<NetbirdLoginInstructions code={netbird.loginCode} />}
          href={netbird.loginURL}
        />
      );
    // The client retries connection errors with its saved credentials.
    if (netbird.state === "connecting")
      return <LinkCard {...card} description={m.netbird_connecting()} state="waiting" />;
    return (
      <LinkCard
        {...card}
        title={netbird.enabled ? m.netbird_login_title() : m.netbird_enable_title()}
        description={
          netbird.managementURL && netbird.managementURL !== defaultNetbirdServerURL ? (
            <span className="wrap-anywhere">{netbird.managementURL}</span>
          ) : netbird.enabled ? (
            m.netbird_login_description()
          ) : (
            m.netbird_description()
          )
        }
        onClick={connectNetbird}
        loading={startingNetbird}
        testId="welcome-netbird"
      />
    );
  };

  const cloudCard = () => {
    if (!cloud) return null;
    const card = {
      title: m.welcome_remote_cloud_title(),
      art: !isPhone && !(showTailscale && netbird) && <CloudArt />,
    };
    if (cloudOn)
      return <LinkCard {...card} description={m.welcome_remote_cloud_connected()} state="done" />;
    if (!deviceId) return null;
    return (
      <LinkCard
        {...card}
        description={m.welcome_remote_cloud()}
        onClick={adoptCloud}
        loading={adopting}
        testId="welcome-cloud"
      />
    );
  };

  const connected = tailscaleOn || netbirdOn || cloudOn;
  const netbirdFailure = netbird?.error || netbirdError;

  return (
    <Page
      title={m.welcome_remote_title()}
      description={m.welcome_remote_description()}
      step={step(2)}
      sku={sku}
    >
      {link === "open" ? (
        <>
          <LinkCards>
            {tailscaleCard()}
            {netbirdCard()}
            {cloudCard()}
          </LinkCards>
          {error && <InlineError text={error} />}
          {netbirdFailure && !netbirdOn && !startingNetbird && (
            <InlineError text={m.netbird_connect_failed({ error: netbirdFailure })} />
          )}
          <div className="flex flex-col items-center">
            {connected ? (
              <Button
                size="LG"
                theme="primary"
                fullWidth
                textAlign="center"
                text={m.continue()}
                onClick={() => navigate("/welcome/update")}
              />
            ) : (
              <Button
                size="SM"
                theme="subtle"
                text={m.welcome_not_now()}
                onClick={() => navigate("/welcome/update")}
              />
            )}
          </div>
        </>
      ) : (
        <Waiting link={link} />
      )}
    </Page>
  );
}

export function WelcomeHttpsRoute() {
  const { sku, link } = useOutletContext<WelcomeContext>();
  const navigate = useNavigate();
  const { status, send } = useTailscaleStatus();
  const [tls, setTls] = useState<TLSState | null>(null);
  const [confirm, setConfirm] = useState(false);
  const [saving, setSaving] = useState<TLSState["mode"] | null>(null);
  const [error, setError] = useState<string | null>(null);

  const read = useCallback(() => {
    void send("getTLSState", {}, resp => {
      if ("error" in resp) setError(errorText(resp));
      else setTls(resp.result as TLSState);
      setSaving(null);
    });
  }, [send]);

  const retry = () => {
    setError(null);
    read();
  };

  useEffect(read, [read]);

  const trusted = tailnetState(status) === "ready";
  const name = tailnetName(status);

  const on = tls !== null && tls.mode !== "disabled";
  const certified = tls?.mode === "tailscale";
  const host = certified ? (tls.tailscale?.domain ?? "") : window.location.hostname;
  const here = window.location.protocol === "https:" && window.location.hostname === host;

  if (certified && tls.tailscale?.state !== "on" && !saving)
    return <Navigate to="/welcome/certificate" replace />;

  const save = (mode: TLSState["mode"], done: () => void) => {
    setSaving(mode);
    setError(null);
    void send("setTLSState", { state: { mode } }, resp => {
      const failure = errorText(resp);
      if (failure) {
        setSaving(null);
        setError(failure);
        return;
      }
      done();
    });
  };

  const openSecure = () => {
    if (here) navigate("/");
    else if (certified) void openTrusted(host, navigate);
    else window.location.assign(`https://${host}/`);
  };

  const turnOn = (mode: "tailscale" | "self-signed") =>
    save(mode, () => {
      if (mode === "tailscale") {
        navigate("/welcome/certificate", { replace: true });
        return;
      }
      read();
      if (window.location.protocol === "https:") navigate("/");
      else window.location.assign(`https://${window.location.hostname}/`);
    });

  const selfSigned = on ? !certified && !here : !trusted;

  return (
    <Page
      title={on ? m.welcome_https_on_title() : m.welcome_https_title()}
      description={on ? m.welcome_https_on_description() : m.welcome_https_description()}
      step={step(3)}
      sku={sku}
      footer={
        link !== "open" || !selfSigned
          ? undefined
          : on
            ? m.welcome_https_on_self_signed()
            : m.welcome_https_self_signed()
      }
    >
      <FeatureTiles
        features={[
          {
            icon: VideocameraIcon,
            title: m.host_media_camera(),
            description: m.welcome_https_camera(),
          },
          {
            icon: MicrophoneIcon,
            title: m.host_media_microphone(),
            description: m.welcome_https_microphone(),
          },
          {
            icon: KeyboardIcon,
            title: m.welcome_https_shortcuts_title(),
            description: m.welcome_https_shortcuts(),
          },
          ...((on ? certified : trusted)
            ? [
                {
                  icon: ShieldCheckIcon,
                  title: m.welcome_https_trusted_title(),
                  description: m.welcome_https_trusted(),
                },
              ]
            : []),
        ]}
      />
      {link !== "open" ? (
        <Waiting link={link} />
      ) : on ? (
        <>
          {error && <InlineError text={error} />}
          <div className="flex flex-col items-center gap-2">
            <Button
              size="LG"
              theme="primary"
              fullWidth
              textAlign="center"
              text={here ? m.continue() : m.welcome_https_open()}
              disabled={saving !== null}
              onClick={openSecure}
            />
            {!here && (
              <Button
                size="SM"
                theme="subtle"
                text={m.welcome_https_turn_off()}
                loading={saving !== null}
                onClick={() => save("disabled", read)}
              />
            )}
          </div>
        </>
      ) : (
        <>
          {error && <InlineError text={error} onRetry={tls === null ? retry : undefined} />}
          <div className="flex flex-col items-center gap-2">
            <Button
              size="LG"
              theme="primary"
              fullWidth
              textAlign="center"
              text={m.welcome_https_title()}
              loading={saving !== null}
              disabled={tls === null}
              onClick={() => (trusted ? setConfirm(true) : turnOn("self-signed"))}
            />
            <Button
              size="SM"
              theme="subtle"
              text={m.welcome_not_now()}
              disabled={saving !== null}
              onClick={() => navigate("/")}
            />
          </div>
        </>
      )}
      <TailscaleHttpsDialog
        open={confirm}
        name={name}
        onClose={() => setConfirm(false)}
        onConfirm={() => {
          setConfirm(false);
          turnOn("tailscale");
        }}
      />
    </Page>
  );
}

async function openTrusted(name: string, navigate: (to: string) => void | Promise<void>) {
  if (window.location.protocol === "https:" && window.location.hostname === name) {
    void navigate("/");
    return;
  }
  try {
    await fetch(`https://${name}/device/status`, {
      mode: "no-cors",
      cache: "no-store",
      signal: AbortSignal.timeout(8000),
    });
  } catch {
    void navigate("/");
    return;
  }
  window.location.assign(`https://${name}/`);
}

export function WelcomeCertificateRoute() {
  const { sku, link } = useOutletContext<WelcomeContext>();
  const navigate = useNavigate();
  const [tls, setTls] = useState<TLSState | null>(null);
  const [waited, setWaited] = useState(false);
  const events = useRef(0);
  const { send } = useJsonRpc(
    useCallback((event: JsonRpcRequest) => {
      if (event.method !== "tlsState") return;
      events.current += 1;
      setTls(event.params as TLSState);
    }, []),
  );

  useEffect(() => {
    if (link !== "open") return;
    const seen = events.current;
    void send("getTLSState", {}, resp => {
      if (!("error" in resp) && events.current === seen) setTls(resp.result as TLSState);
    });
  }, [send, link]);

  const cert = tls?.tailscale;
  const name = cert?.domain ?? "";
  const ready = cert?.state === "on";
  const progress = useEstimatedProgress(cert?.state === "getting", ready);

  useEffect(() => {
    if (cert && !ready) setWaited(true);
  }, [cert, ready]);

  useEffect(() => {
    if (ready && waited) void openTrusted(name, navigate);
  }, [ready, waited, name, navigate]);

  if (tls && (tls.mode !== "tailscale" || (ready && !waited)))
    return <Navigate to="/welcome/https" replace />;

  return (
    <Page
      title={m.welcome_certificate_title()}
      description={m.welcome_certificate_description()}
      step={step(3)}
      sku={sku}
    >
      {link !== "open" ? (
        <Waiting link={link} />
      ) : cert?.state === "failed" ? (
        <>
          <InlineError
            text={
              cert.retryAfter
                ? m.access_tls_tailscale_rate_limited({ time: formatRetryAfter(cert.retryAfter) })
                : `${m.access_tls_tailscale_failed()}. ${m.access_tls_tailscale_unreachable()}`
            }
          />
          <Button
            size="LG"
            theme="primary"
            fullWidth
            textAlign="center"
            text={m.continue()}
            onClick={() => navigate("/")}
          />
        </>
      ) : cert ? (
        <div className="rounded-xl bg-surface p-4">
          <UpdatingStatusCard
            label={`https://${name}`}
            part={{
              pending: !ready,
              status: ready ? m.welcome_certificate_opening() : m.welcome_certificate_waiting(),
              progress,
              complete: ready,
            }}
          />
        </div>
      ) : (
        <LoadingSpinner className="size-5 text-accent-ink" />
      )}
    </Page>
  );
}

export function WelcomeUpdateRoute() {
  const { sku, update, link } = useOutletContext<WelcomeContext>();
  const navigate = useNavigate();
  const { view, start, checkError, otaState, appVersion, systemVersion, nextApp, nextSystem } =
    update;

  const waiting = view === "idle" || view === "checking";
  if (waiting && link === "failed") return <Navigate to="/" replace />;
  if (view === "upToDate" || view === "updated" || checkError)
    return <Navigate to="/welcome/https" replace />;

  if (waiting) {
    return (
      <Page title={m.welcome_update_checking()} sku={sku}>
        <LoadingSpinner className="size-5 text-accent-ink" />
      </Page>
    );
  }

  if (view === "updating") {
    const active = update.parts.length > 0 && !update.rebooting;
    return (
      <Page
        title={m.general_update_updating_title()}
        description={m.general_update_updating_description()}
        sku={sku}
      >
        {active ? (
          <div className="space-y-4 rounded-xl bg-surface p-4">
            {update.parts.map(({ label, id, part }) => (
              <UpdatingStatusCard key={id} label={label} part={part} testIdPrefix={id} />
            ))}
          </div>
        ) : (
          <div className="flex items-center gap-x-2.5 text-sm leading-5 text-ink-muted">
            <LoadingSpinner className="size-4 text-accent-ink" />
            {update.rebooting ? m.general_update_rebooting() : m.general_update_status_fetching()}
          </div>
        )}
      </Page>
    );
  }

  const failed = view === "failed";
  const version = nextApp ?? nextSystem ?? "";
  const current = nextApp ? appVersion : systemVersion;

  return (
    <Page
      title={failed ? m.general_update_error_title() : m.welcome_update_title({ version })}
      description={failed ? undefined : m.welcome_update_description({ version: current ?? "" })}
      sku={sku}
    >
      {failed && otaState.error && <InlineError text={otaState.error} />}
      <div className="flex flex-col items-center gap-2">
        {!failed && (
          <Button
            size="LG"
            theme="primary"
            fullWidth
            textAlign="center"
            text={m.general_update_now_button()}
            onClick={start}
            data-testid="update-now-button"
          />
        )}
        {failed ? (
          <Button
            size="LG"
            theme="primary"
            fullWidth
            textAlign="center"
            text={m.continue()}
            onClick={() => navigate("/welcome/https")}
          />
        ) : (
          <Button
            size="SM"
            theme="subtle"
            text={m.welcome_not_now()}
            onClick={() => navigate("/welcome/https")}
          />
        )}
      </div>
    </Page>
  );
}
