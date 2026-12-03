import type { Config } from "tailwindcss";

const config: Config = {
  content: [
    "./app/**/*.{js,ts,jsx,tsx,mdx}",
    "./components/**/*.{js,ts,jsx,tsx,mdx}",
  ],
  theme: {
    extend: {
      colors: {
        // Brand
        primary: {
          DEFAULT: "#FD4C38",
          tint: "#FFE8E5",
        },
        accent: {
          DEFAULT: "#85D0B1",
          tint: "#F4F200",
        },
        ink: "#1A1C20",
        bg: "#FBFBFC",
        warm: "#F0F1F3",
        "warm-alt": "#F9F9FB",
        surface: "#FFFFFF",
        line: "#E8EAED",
        "line-soft": "#ECEEF0",
        "line-faint": "#F1F2F3",
        // Status (semantic)
        success: {
          DEFAULT: "#168A69",
          dark: "#13785D",
          bg: "#E7F8F1",
        },
        warning: {
          DEFAULT: "#846B00",
          alt: "#987000",
          bg: "#FFF8D5",
          "bg-alt": "#FFF9D8",
        },
        info: {
          DEFAULT: "#17775E",
          bg: "#F6FCF9",
        },
        muted: {
          DEFAULT: "#60636A",
          fg: "#696c73",
          "fg-2": "#686B72",
          "fg-3": "#73767C",
          "fg-4": "#777B82",
          "fg-5": "#868A91",
          "fg-6": "#90949A",
          "fg-7": "#9A9DA3",
          "fg-8": "#A0A4AA",
        },
      },
      fontFamily: {
        sans: ["var(--font-jakarta)", "system-ui", "sans-serif"],
        mono: ["var(--font-plex)", "ui-monospace", "monospace"],
      },
      borderRadius: {
        xs: "4px",
        sm: "8px",
        md: "12px",
        lg: "16px",
        xl: "24px",
        pill: "9999px",
      },
      boxShadow: {
        card: "0 1px 2px rgba(0,0,0,0.05)",
        runtime: "0 8px 24px rgba(26,28,32,0.12)",
        runtimeDark: "0 8px 24px rgba(26,28,32,0.18)",
      },
      letterSpacing: {
        tightish: "-0.4px",
        tighter2: "-1px",
        tighter3: "-1.3px",
        tighter4: "-2.7px",
      },
      fontSize: {
        eyebrow: ["10px", { lineHeight: "1.2", letterSpacing: "0.1em" }],
        "display-1": ["54px", { lineHeight: "1.1" }],
        "display-2": ["32px", { lineHeight: "1.2" }],
        "h-1": ["26px", { lineHeight: "1.2" }],
        "h-2": ["24px", { lineHeight: "1.2" }],
        "h-3": ["15px", { lineHeight: "1.3" }],
        "h-4": ["14px", { lineHeight: "1.3" }],
        "h-5": ["13px", { lineHeight: "1.3" }],
        "body": ["13px", { lineHeight: "1.5" }],
        "body-lg": ["16px", { lineHeight: "1.7" }],
        "body-sm": ["12px", { lineHeight: "1.5" }],
        "body-xs": ["11px", { lineHeight: "1.4" }],
        "body-xxs": ["10px", { lineHeight: "1.3" }],
        "stat": ["26px", { lineHeight: "1" }],
        "metric": ["17px", { lineHeight: "1" }],
      },
    },
  },
  plugins: [],
};

export default config;
