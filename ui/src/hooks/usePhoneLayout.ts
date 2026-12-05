import { useSyncExternalStore } from "react";

const query = "(max-width: 639px), (max-height: 500px) and (pointer: coarse)";

function subscribe(onChange: () => void) {
  const media = window.matchMedia(query);
  media.addEventListener("change", onChange);
  return () => media.removeEventListener("change", onChange);
}

export default function usePhoneLayout() {
  return useSyncExternalStore(subscribe, () => window.matchMedia(query).matches);
}
