import { useEffect, useRef } from "react";

/** Focus, Escape and no scrolling behind. Gives the ref of the close button. */
export function useModal(close: () => void) {
  const button = useRef<HTMLButtonElement>(null);
  const latest = useRef(close);
  latest.current = close;
  useEffect(() => {
    button.current?.focus();
    const escape = (e: KeyboardEvent) => e.key === "Escape" && latest.current();
    addEventListener("keydown", escape);
    document.body.classList.add("modal-open");
    return () => {
      removeEventListener("keydown", escape);
      document.body.classList.remove("modal-open");
    };
  }, []);
  return button;
}
