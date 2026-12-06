import { useSyncExternalStore } from "react";

const media = window.matchMedia("(max-width: 639px), (max-height: 500px) and (pointer: coarse)");

function subscribe(onChange: () => void) {
  media.addEventListener("change", onChange);
  return () => media.removeEventListener("change", onChange);
}

export default function usePhoneLayout() {
  return useSyncExternalStore(subscribe, () => media.matches);
}
