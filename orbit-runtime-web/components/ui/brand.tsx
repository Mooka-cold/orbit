import { cn } from "@/lib/cn";
import Link from "next/link";
import { Orbit } from "lucide-react";

export function Brand({ className, href = "/landing" }: { className?: string; href?: string }) {
  return (
    <Link
      href={href}
      className={cn(
        "inline-flex items-center gap-2 px-2.5 text-[16px] font-extrabold tracking-tightish text-primary",
        className,
      )}
    >
      <Orbit size={20} strokeWidth={2.5} />
      <span>Orbit Runtime</span>
    </Link>
  );
}
