import plugin from "tailwindcss/plugin";

/** @type {import("tailwindcss").Config} */
export default {
  plugins: [
    plugin(function ({ addVariant }) {
      addVariant("disabled-within", `&:has(input:is(:disabled),button:is(:disabled))`);
    }),
    plugin(function ({ addVariant }) {
      addVariant("invalid-within", `&:has(input:is(:invalid))`);
    }),
  ],
};
