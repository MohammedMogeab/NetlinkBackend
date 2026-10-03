import { clsx, type ClassValue } from 'clsx';
import { twMerge } from 'tailwind-merge';

/** The shadcn class helper: conditional classes, with later Tailwind utilities
 *  beating earlier ones instead of both landing in the DOM and the cascade
 *  deciding at random. */
export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}
