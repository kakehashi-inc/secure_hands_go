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
        // Page background, the surfaces on it (cards, header) and the panels
        // over them (dialogs, menus). In the dark theme a nearer surface is
        // lighter.
        canvas: "light-dark(#f5f6f8, #17191e)",
        surface: "light-dark(#ffffff, #20232a)",
        raised: "light-dark(#ffffff, #2a2e37)",
        // Text: primary and secondary.
        ink: "light-dark(#1c2028, #eceef1)",
        muted: "light-dark(#4c5361, #b9bfca)",
        // Background of hovered, focused and selected rows and of switches,
        // and the chosen part of a switch on it.
        subtle: "light-dark(#eceef2, #343944)",
        chosen: "light-dark(#ffffff, #525a6a)",
        // Rules and borders only (never behind text); line-strong for the
        // borders of inputs and check boxes.
        line: {
          DEFAULT: "light-dark(#e1e4ea, #383d48)",
          strong: "light-dark(#828998, #858d9c)",
        },
        // The one accent, for what can be operated, with its hover state, the
        // text drawn on it and the background of selected items.
        accent: {
          DEFAULT: "light-dark(#1f5fb8, #8ab6f5)",
          hover: "light-dark(#184b93, #aecdf9)",
          contrast: "light-dark(#ffffff, #10151d)",
          soft: "light-dark(#e6eefa, #2a3b57)",
        },
        // Deletion and errors.
        danger: {
          DEFAULT: "light-dark(#b3261e, #f4978e)",
          soft: "light-dark(#fbeceb, #46292a)",
          contrast: "light-dark(#ffffff, #1c0f0e)",
        },
        // Expiring soon and cautions.
        warning: {
          DEFAULT: "light-dark(#8a5200, #f0bd66)",
          soft: "light-dark(#fdf3e0, #403420)",
        },
        // Completion.
        success: {
          DEFAULT: "light-dark(#1c6b3a, #86d49b)",
          soft: "light-dark(#e8f5ec, #233b2c)",
        },
        // Guidance: neutral, because it is neither an operation nor a warning.
        info: {
          DEFAULT: "light-dark(#4c5361, #b9bfca)",
          soft: "light-dark(#e9ecf1, #343944)",
        },
        // What is chosen in forced colors: the system colors of a selection.
        highlight: { DEFAULT: "Highlight", ink: "HighlightText" },
        // Backdrop behind dialogs.
        overlay: "light-dark(rgb(28 32 40 / .4), rgb(0 0 0 / .6))",
      },
      // Inputs, cards and dialogs; buttons are pills (rounded-full).
      borderRadius: {
        md: "0.625rem",
        lg: "1rem",
        xl: "1.25rem",
      },
      // Cards and the panels over the page. The dark theme separates them by
      // the lightness of the surface instead.
      boxShadow: {
        card: "0 1px 2px light-dark(rgb(28 32 40 / .05), transparent), 0 2px 8px light-dark(rgb(28 32 40 / .05), transparent)",
        panel: "0 2px 6px light-dark(rgb(28 32 40 / .06), rgb(0 0 0 / .3)), 0 12px 32px light-dark(rgb(28 32 40 / .14), rgb(0 0 0 / .4))",
      },
      // The entrance of menus and dialogs.
      keyframes: {
        appear: {
          from: { opacity: "0", transform: "translateY(0.375rem) scale(0.985)" },
        },
      },
      animation: {
        appear: "appear 180ms cubic-bezier(0.2, 0, 0, 1)",
      },
    },
  },
  plugins: [],
};
