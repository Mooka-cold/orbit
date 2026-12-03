// Single source of truth for design tokens.
// Mirrors DESIGN.md and the inline styles in the HTML prototype.

export const tokens = {
  color: {
    primary: "#FD4C38",
    primaryTint: "#FFE8E5",
    accent: "#85D0B1",
    accentTint: "#F4F200",
    ink: "#1A1C20",
    bg: "#FBFBFC",
    warm: "#F0F1F3",
    surface: "#FFFFFF",
    line: "#E8EAED",
  },
  radius: {
    xs: 4,
    sm: 8,
    md: 12,
    lg: 16,
    xl: 24,
    pill: 9999,
  },
  space: {
    xs: 4,
    sm: 8,
    md: 12,
    lg: 16,
    xl: 24,
    "2xl": 32,
    "3xl": 40,
    "4xl": 48,
    "5xl": 56,
    "6xl": 64,
  },
} as const;

export type Tokens = typeof tokens;
