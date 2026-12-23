import { cn } from "cn";

import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { initials, tintOf } from "@/lib/avatar";

const sizes = { sm: "size-7 text-[0.65rem]", md: "size-10 text-sm", lg: "size-20 text-2xl" } as const;

// MemberAvatar is a member's picture, or their initials on a tint
// of their own, by their name, when they have none.
export function MemberAvatar({ name, src, size = "md", className }: { name: string; src?: string; size?: keyof typeof sizes; className?: string }) {
  return (
    <Avatar className={cn("rounded-full", sizes[size], className)}>
      {src && <AvatarImage src={src} alt="" />}
      <AvatarFallback className={cn("font-semibold", tintOf(name))}>{initials(name)}</AvatarFallback>
    </Avatar>
  );
}
