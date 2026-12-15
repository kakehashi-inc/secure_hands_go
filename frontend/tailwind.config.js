/** @type {import('tailwindcss').Config} */
// Tailwind v4 does not load this file by itself: scss/tailwind.css pulls it in
// with "@config". The design tokens live here and nowhere else.
//
// Every color is light-dark(light value, dark value). The color-scheme of
// <html> picks one: data-theme="light" or "dark" fixes it, and without
// data-theme the OS preference decides (see scss/tailwind.css).
export default {
  content: ["./index.html", "./src/**/*.{ts,tsx}"],
  theme: {
    extend: {
      fontFamily: {
        sans: ["system-ui", "-apple-system", '"Segoe UI"', "Roboto", '"Noto Sans"', "sans-serif"],
        icon: ['"Material Icons"', "sans-serif"],
      },
      colors: {
        // Page background and raised surfaces (cards, header).
        canvas: "light-dark(#f8fafc, #0b0f17)",
        surface: "light-dark(#ffffff, #111827)",
        // Text: primary and secondary.
        ink: "light-dark(#0f172a, #e5e7eb)",
        muted: "light-dark(#475569, #9ca3af)",
        // Background of hovered, focused and selected rows and of segments.
        subtle: "light-dark(#f1f5f9, #172033)",
        // Rules and borders only (never behind text); line-strong for the
        // borders of inputs and check boxes.
        line: {
          DEFAULT: "light-dark(#e2e8f0, #1f2937)",
          strong: "light-dark(#78869b, #6b7280)",
        },
        // Interactive accent with its hover state, the text drawn on it and
        // the background of selected items.
        accent: {
          DEFAULT: "light-dark(#4f46e5, #818cf8)",
          hover: "light-dark(#4338ca, #a5b4fc)",
          contrast: "light-dark(#ffffff, #0b0f17)",
          soft: "light-dark(#eef2ff, #1e1b4b)",
        },
        // Deletion and errors.
        danger: {
          DEFAULT: "light-dark(#b91c1c, #f87171)",
          soft: "light-dark(#fef2f2, #2a1215)",
          contrast: "light-dark(#ffffff, #0b0f17)",
        },
        // Expiring soon and cautions.
        warning: {
          DEFAULT: "light-dark(#b45309, #fbbf24)",
          soft: "light-dark(#fffbeb, #2a1f0a)",
        },
        // Completion.
        success: {
          DEFAULT: "light-dark(#15803d, #4ade80)",
          soft: "light-dark(#f0fdf4, #0f2418)",
        },
        // Guidance.
        info: {
          DEFAULT: "light-dark(#0369a1, #38bdf8)",
          soft: "light-dark(#eff6ff, #0c1f33)",
        },
        // Backdrop behind dialogs.
        overlay: "light-dark(rgb(15 23 42 / .5), rgb(0 0 0 / .6))",
      },
    },
  },
  plugins: [],
};
