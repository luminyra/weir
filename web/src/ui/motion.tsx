import { type HTMLMotionProps, MotionConfig, motion } from "motion/react";
import type { HTMLAttributes, ReactNode, Ref } from "react";

// The console animates with Motion. Popups follow Base UI's guide: the
// popup renders as a motion element, Base UI waits for its opacity
// animation before it unmounts it, and AnimatePresence plays the exit.
// Motion writes styles through the DOM, which the CSP's style-src allows.

export const ease = [0.22, 1, 0.36, 1] as const;
export const enter = { duration: 0.18, ease };
export const leave = { duration: 0.12, ease };

// MotionProvider sets the default timing and turns movement off when the
// system asks for reduced motion.
export function MotionProvider({ children }: { children: ReactNode }) {
  return (
    <MotionConfig reducedMotion="user" transition={enter}>
      {children}
    </MotionConfig>
  );
}

type Props = HTMLAttributes<HTMLElement> & { ref?: Ref<HTMLElement> };

// A popup starts small and a few pixels towards its anchor.
function hidden(side?: string) {
  const nudge = side === "top" ? { y: 4 } : side === "left" || side === "inline-start" ? { x: 4 } : side === "right" || side === "inline-end" ? { x: -4 } : { y: -4 };
  return { opacity: 0, scale: 0.97, ...nudge };
}
const shown = { opacity: 1, scale: 1, x: 0, y: 0 };

// popup is a render function for a Base UI popup inside AnimatePresence:
// a menu, popover, tooltip or combobox list.
export function popup(props: Props, state: { side?: string }) {
  return <motion.div {...(props as HTMLMotionProps<"div">)} initial={hidden(state.side)} animate={{ ...shown, transition: enter }} exit={{ ...hidden(state.side), transition: leave }} />;
}

// keptPopup animates a popup that stays mounted while closed, as a
// select's does after its first use.
export function keptPopup(props: Props, state: { side?: string; open: boolean }) {
  return <motion.div {...(props as HTMLMotionProps<"div">)} initial={false} animate={state.open ? { ...shown, transition: enter } : { ...hidden(state.side), transition: leave }} />;
}

export function backdrop(props: Props) {
  return <motion.div {...(props as HTMLMotionProps<"div">)} initial={{ opacity: 0 }} animate={{ opacity: 1 }} exit={{ opacity: 0, transition: leave }} />;
}

// dialog rises a little and grows into place.
export function dialog(props: Props) {
  const from = { opacity: 0, scale: 0.97, y: 6 };
  return <motion.div {...(props as HTMLMotionProps<"div">)} initial={from} animate={{ opacity: 1, scale: 1, y: 0, transition: { duration: 0.2, ease } }} exit={{ ...from, transition: leave }} />;
}

// drawer slides in from the left edge.
export function drawer(props: Props) {
  const from = { opacity: 0, x: "-100%" };
  return <motion.div {...(props as HTMLMotionProps<"div">)} initial={from} animate={{ opacity: 1, x: 0, transition: { duration: 0.22, ease } }} exit={{ ...from, transition: { duration: 0.16, ease } }} />;
}

// FadeIn brings freshly loaded content in.
export function FadeIn({ children, className, as = "div" }: { children: ReactNode; className?: string; as?: "div" | "p" | "span" | "main" }) {
  const Tag = motion[as];
  return (
    <Tag className={className} initial={{ opacity: 0, y: 4 }} animate={{ opacity: 1, y: 0 }}>
      {children}
    </Tag>
  );
}
