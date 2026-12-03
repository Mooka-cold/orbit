import clsx, { type ClassValue } from "clsx";

/** Tailwind-aware className combiner. */
export function cn(...inputs: ClassValue[]): string {
  return clsx(inputs);
}
