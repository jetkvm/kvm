import { useEffect, useState, type ReactNode } from "react";
import { Link } from "react-router";

import JetKVMRender from "@assets/jetkvm-render.webp";
import MiniRender from "@assets/jetkvm-mini-render.webp";
import LogoBlueIcon from "@assets/logo-blue.svg";
import LogoWhiteIcon from "@assets/logo-white.svg";
import { cx } from "@/cva.config";
import { m } from "@localizations/messages.js";

let entered = false;

const spotlight =
  "radial-gradient(70% 60% at 50% 40%, #ffffff 0%, rgba(255,255,255,0.7) 40%, rgba(255,255,255,0) 75%)";

const keyRows = [15, 15, 15, 15];
const keyCount = keyRows.reduce((sum, row) => sum + row, 0);

function Keys() {
  const [lit, setLit] = useState(37);
  useEffect(() => {
    if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const timer = window.setInterval(() => setLit(current => (current * 17 + 23) % keyCount), 450);
    return () => window.clearInterval(timer);
  }, []);
  let index = 0;
  const key = "h-10 rounded-lg bg-column/50 ring-1 ring-line transition-colors duration-300";
  return (
    <div
      aria-hidden
      className="absolute inset-x-0 bottom-0 flex flex-col items-center gap-2 pb-6"
      style={{ maskImage: "linear-gradient(to top, black 10%, transparent 85%)" }}
    >
      {keyRows.map((count, row) => (
        <div key={row} className="flex gap-2" style={{ marginLeft: row * 14 }}>
          {Array.from({ length: count }, () => {
            const position = index++;
            return (
              <span
                key={position}
                className={cx(
                  key,
                  "w-10 shrink-0",
                  position === lit && "bg-accent/15 ring-accent/50",
                )}
              />
            );
          })}
        </div>
      ))}
      <span className={cx(key, "w-80")} />
    </div>
  );
}

function ProductTile({
  src,
  className,
  delay,
  keys,
}: {
  src: string;
  className: string;
  delay?: number;
  keys?: boolean;
}) {
  return (
    <div
      className={cx(
        "relative flex min-h-0 items-center justify-center overflow-hidden rounded-md bg-surface",
        delay !== undefined && "motion-safe:animate-arrive",
      )}
      style={delay === undefined ? undefined : { animationDelay: `${delay}ms` }}
    >
      <div
        className="absolute inset-0 dark:opacity-[0.06]"
        style={{ backgroundImage: spotlight }}
      />
      {keys && <Keys />}
      <img
        src={src}
        alt=""
        draggable={false}
        className={cx(
          "relative drop-shadow-[0_24px_24px_rgba(15,23,42,0.16)] select-none",
          className,
        )}
      />
    </div>
  );
}

const render = (sku?: string) => (sku?.startsWith("jetkvm-mini") ? MiniRender : JetKVMRender);

function Products({ sku, enter, keys }: { sku?: string; enter: boolean; keys?: boolean }) {
  const frame = "grid h-full min-h-[560px] gap-3";
  const delay = (index: number) => (enter ? 210 + index * 170 : undefined);
  if (sku) {
    return (
      <div className={frame}>
        <ProductTile
          src={render(sku)}
          className="w-[38%] max-w-[360px]"
          delay={delay(0)}
          keys={keys}
        />
      </div>
    );
  }
  return (
    <div className={cx(frame, "grid-rows-2")}>
      <ProductTile src={MiniRender} className="w-[25%] max-w-[234px]" delay={delay(0)} />
      <ProductTile src={JetKVMRender} className="w-[28%] max-w-[260px]" delay={delay(1)} />
    </div>
  );
}

export function FlowPage({
  title,
  description,
  step,
  action,
  sku,
  footer,
  intro,
  children,
}: {
  title: string;
  description?: ReactNode;
  step?: { current: number; total: number };
  action?: ReactNode;
  sku?: string;
  footer?: ReactNode;
  intro?: boolean;
  children?: ReactNode;
}) {
  const [enter] = useState(() => !entered);
  useEffect(() => {
    entered = true;
  }, []);
  let order = 0;
  const rise = () => ({ animationDelay: `${100 + order++ * 230}ms` });

  return (
    <div className="grid min-h-dvh grid-rows-[auto_1fr] bg-column lg:grid-cols-2 lg:grid-rows-1 lg:overflow-x-clip">
      <div className="contents lg:relative lg:col-start-1 lg:row-start-1 lg:flex lg:w-[calc(100%-3rem)] lg:max-w-[38rem] lg:flex-col lg:justify-self-center lg:border-l lg:border-dashed lg:border-line-strong lg:px-12">
        <div className="absolute inset-y-0 right-[calc(100%+1px)] hidden w-screen bg-canvas lg:block" />
        <header className="col-start-1 row-start-1 flex h-12 items-center justify-between px-6 sm:px-10 lg:h-20 lg:px-0">
          <Link to="/" className="shrink-0">
            <img src={LogoBlueIcon} alt="JetKVM" className="h-6 lg:h-7 dark:hidden" />
            <img src={LogoWhiteIcon} alt="JetKVM" className="hidden h-6 lg:h-7 dark:block" />
          </Link>
        </header>
        <main className="row-start-2 flex justify-center px-6 pt-8 pb-14 sm:px-10 lg:flex-1 lg:px-0 lg:pt-[clamp(2rem,16dvh,11rem)] lg:pb-16">
          <div
            className={cx("w-full max-w-md lg:max-w-none", intro && "max-lg:flex max-lg:flex-col")}
          >
            {step && (
              <div
                className="mb-6 flex items-center gap-1 motion-safe:animate-rise"
                style={rise()}
                role="progressbar"
                aria-valuemin={1}
                aria-valuemax={step.total}
                aria-valuenow={step.current + 1}
                aria-label={m.step_counter_step({ step: step.current + 1 })}
              >
                {Array.from({ length: step.total }, (_, index) => (
                  <span
                    key={index}
                    className={cx(
                      "size-1.5 rounded-full",
                      index <= step.current ? "bg-accent" : "bg-accent/25",
                    )}
                  />
                ))}
              </div>
            )}
            <div>
              <h1
                className="text-4xl leading-10 font-semibold tracking-[-0.022em] text-balance text-ink motion-safe:animate-rise lg:text-[44px] lg:leading-[1.08]"
                style={rise()}
              >
                {title}
              </h1>
              {description && (
                <p
                  className="mt-2 text-[17px] leading-7 text-pretty text-ink-muted motion-safe:animate-rise lg:mt-3 lg:text-lg lg:leading-8"
                  style={rise()}
                >
                  {description}
                </p>
              )}
            </div>
            {children && (
              <div
                className={cx(
                  "mt-8 motion-safe:animate-rise lg:mt-10",
                  intro
                    ? "max-lg:flex max-lg:flex-1 max-lg:flex-col max-lg:gap-4 lg:space-y-4"
                    : "space-y-4",
                )}
                style={rise()}
              >
                {intro && (
                  <div className="grid min-h-[220px] flex-1 lg:hidden">
                    <ProductTile src={render(sku)} className="w-[44%] max-w-[210px]" />
                  </div>
                )}
                {children}
              </div>
            )}
            {footer && (
              <div
                className="mt-6 text-[13px] leading-5 text-pretty text-ink-subtle motion-safe:animate-rise lg:text-sm"
                style={rise()}
              >
                {footer}
              </div>
            )}
          </div>
        </main>
      </div>
      {action && (
        <div className="z-10 col-start-1 row-start-1 flex h-12 items-center self-start justify-self-end pr-4 sm:pr-8 lg:h-20 lg:pr-6">
          {action}
        </div>
      )}
      <div className="col-start-2 row-start-1 hidden p-3 lg:block">
        <Products sku={sku} enter={enter} keys={intro} />
      </div>
    </div>
  );
}
