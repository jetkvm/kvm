import {
  Children,
  Fragment,
  isValidElement,
  type ReactElement,
  type ReactNode,
  useContext,
  useEffect,
  useRef,
  useState,
} from "react";

import { Button } from "@components/Button";

import { CaseContext, FlowContext } from "./caseContext";
import { startState } from "./play";

export type Play = (root: HTMLElement) => void | Promise<void>;

interface CaseProps {
  title: string;
  children: ReactNode;
  className?: string;
  scenario?: string;
  play?: Play;
  width?: number;
}

const caseId = (title: string) => title.toLowerCase().replace(/[^a-z0-9]+/g, "-");

function select(entry: string, id: string) {
  const { parent } = window;
  const frames =
    parent === window ? [window] : Array.from(parent.frames, (_, index) => parent.frames[index]);
  for (const frame of frames) frame.location.hash = `${entry}/${id}`;
}

export function Flow({ children }: { children: ReactNode }) {
  const { entry, only } = useContext(CaseContext);
  const cases = Children.toArray(children).filter((child): child is ReactElement<CaseProps> =>
    isValidElement<CaseProps>(child),
  );
  const states = cases.map(({ props }) => ({
    id: caseId(props.title),
    scenario: props.scenario ?? "default",
  }));
  const index = Math.max(
    0,
    states.findIndex(state => state.id === only),
  );
  const { id, scenario } = states[index];
  const [run, setRun] = useState(0);
  const [started, setStarted] = useState<string | null>(null);
  const nav = useRef<HTMLElement>(null);
  const key = `${id}:${run}`;

  useEffect(() => {
    let current = true;
    void startState(scenario).then(() => {
      if (current) setStarted(key);
    });
    return () => {
      current = false;
    };
  }, [key, scenario]);

  useEffect(() => () => void startState("default"), []);

  const open = (position: number) => {
    if (position === index) setRun(run + 1);
    else select(entry, states[position].id);
  };

  const openRef = useRef(open);
  useEffect(() => {
    openRef.current = open;
  });

  useEffect(() => {
    const openInert = (event: MouseEvent) => {
      const items = nav.current;
      if (!items || items.contains(event.target as Node)) return;
      const position = [...items.children].findIndex(item => {
        const { left, right, top, bottom } = item.getBoundingClientRect();
        return (
          event.clientX >= left &&
          event.clientX <= right &&
          event.clientY >= top &&
          event.clientY <= bottom
        );
      });
      if (position >= 0) openRef.current(position);
    };
    document.addEventListener("click", openInert, true);
    return () => document.removeEventListener("click", openInert, true);
  }, []);

  return (
    <div className="flex flex-col gap-6 md:flex-row md:items-start">
      <nav
        ref={nav}
        className="flex shrink-0 gap-1 overflow-x-auto md:w-60 md:flex-col md:gap-0.5 md:overflow-visible"
      >
        {cases.map(({ props }, position) => (
          <Button
            key={states[position].id}
            size="SM"
            theme={position === index ? "light" : "blank"}
            fullWidth
            textAlign="left"
            className="shrink-0"
            text={props.title}
            onClick={() => open(position)}
          />
        ))}
      </nav>
      <FlowContext value={true}>
        {started === key && <Fragment key={key}>{cases[index]}</Fragment>}
      </FlowContext>
    </div>
  );
}

export function Case({
  title,
  children,
  className = "flex flex-wrap items-start gap-3",
  play,
  width,
}: CaseProps) {
  const { entry, only } = useContext(CaseContext);
  const inFlow = useContext(FlowContext);
  const id = caseId(title);
  const root = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!root.current || !play) return;
    void Promise.resolve(play(root.current)).catch(error => console.error("[lab]", error));
  }, [play]);

  if (inFlow) {
    return (
      <div ref={root} className={className} style={{ width: width ?? 420, maxWidth: "100%" }}>
        {children}
      </div>
    );
  }

  if (only && only !== id) return null;

  return (
    <section className="space-y-3">
      {only && (
        <a href={`#${entry}`} className="block text-xs text-accent-ink hover:underline">
          Show all cases
        </a>
      )}
      <a
        href={`#${entry}/${id}`}
        className="block text-xs font-semibold tracking-wide text-ink-subtle uppercase hover:text-accent-ink"
      >
        {title}
      </a>
      <div ref={root} className={className}>
        {children}
      </div>
    </section>
  );
}
