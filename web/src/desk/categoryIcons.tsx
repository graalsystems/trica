import type { ReactElement } from "react";

/*
 * The icons a category of the service desk may name (definitions: categories[].icon). The
 * list is closed: a name the definitions use is one of these, and the server refuses any
 * other. Internal/desk's CategoryIcons holds the same names, and a Go test reads this line.
 * Nothing here comes from the definitions but a name used as a key.
 */
export const CATEGORY_ICON_NAMES = ["laptop", "key", "shield", "users", "building", "wallet", "cart", "wrench", "alert", "cloud", "document", "briefcase", "mail", "phone", "question", "star"] as const;

export type CategoryIconName = (typeof CATEGORY_ICON_NAMES)[number];

const CATEGORY_PATHS = {
  laptop: <path d="M5 5.5h14a1 1 0 0 1 1 1V16H4V6.5a1 1 0 0 1 1-1zM2 19.5h20M9 16v3.5h6V16" />,
  key: <path d="M14.5 9.5a4.5 4.5 0 1 1-1.3-3.2 4.5 4.5 0 0 1 1.3 3.2zM13 12.5 21 20.5M17.5 17l2-2M15 14.5l2-2" />,
  shield: <path d="M12 2.5 4.5 5.5v6c0 5 3.2 8.6 7.5 10 4.3-1.4 7.5-5 7.5-10v-6zM8.5 12l2.5 2.5 4.5-5" />,
  users: <path d="M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM2.5 20c0-3.6 2.9-6 6.5-6s6.5 2.4 6.5 6M16 4.5a3.5 3.5 0 0 1 0 6.5M18 14.5c2 .7 3.5 2.4 3.5 5.5" />,
  building: <path d="M5 21V3.5h10V21M15 9h4v12M3 21h18M8.5 7.5h3M8.5 11.5h3M8.5 15.5h3" />,
  wallet: <path d="M3 7.5a2 2 0 0 1 2-2h13v3.5M3 7.5V18a2 2 0 0 0 2 2h14.5a1 1 0 0 0 1-1V9.5a1 1 0 0 0-1-1H5a2 2 0 0 1-2-1zM16.5 14h.01" />,
  cart: <path d="M2.5 4h3l2.2 11h10.6l2-8H6.5M9.5 20h.01M17 20h.01" />,
  wrench: <path d="M14.5 6.5a4 4 0 0 0 5 5L21 13l-3 3-1.5-1.5-8 8a2 2 0 0 1-3-3l8-8L12 10l-3-3 3-3z" />,
  alert: <path d="M12 3.5 2.5 20h19zM12 10v4.5M12 17.5h.01" />,
  cloud: <path d="M7 19a4.5 4.5 0 0 1-.6-9A6 6 0 0 1 18 9.5a4.8 4.8 0 0 1-.5 9.5z" />,
  document: <path d="M6 2.5h8l5 5V21.5H6zM14 2.5v5h5M9 12.5h7M9 16.5h7" />,
  briefcase: <path d="M3 8h18v12H3zM8.5 8V5.5a1 1 0 0 1 1-1h5a1 1 0 0 1 1 1V8M3 13.5h18" />,
  mail: <path d="M3 5.5h18v13H3zM3.5 6.5 12 13l8.5-6.5" />,
  phone: <path d="M6.5 3h3l1.5 4.5-2 1.5a11 11 0 0 0 6 6l1.5-2 4.5 1.5v3a2 2 0 0 1-2 2C10.5 19.5 4.5 13.5 4.5 5a2 2 0 0 1 2-2z" />,
  question: <path d="M12 21.5a9.5 9.5 0 1 0 0-19 9.5 9.5 0 0 0 0 19zM9.2 9.5a2.8 2.8 0 1 1 4.4 2.3c-.9.6-1.6 1.2-1.6 2.2M12 17.5h.01" />,
  star: <path d="m12 3 2.7 5.6 6.1.8-4.5 4.2 1.1 6-5.4-2.9-5.4 2.9 1.1-6L3.2 9.4l6.1-.8z" />,
} satisfies Record<CategoryIconName, ReactElement>;

/** A category's icon: the drawing of a name of the closed list, a neutral one for any other. */
export function CategoryIcon({ name, className }: { name?: string; className?: string }) {
  const known = (CATEGORY_ICON_NAMES as readonly string[]).includes(name ?? "");
  return (
    <svg className={className ? `icon ${className}` : "icon"} viewBox="0 0 24 24" aria-hidden="true" focusable="false" data-icon={known ? name : "default"}>
      {known ? CATEGORY_PATHS[name as CategoryIconName] : <path d="M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z" />}
    </svg>
  );
}
