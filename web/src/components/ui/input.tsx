import * as React from "react";

export type InputProps = React.InputHTMLAttributes<HTMLInputElement>;

export const Input = React.forwardRef<HTMLInputElement, InputProps>(({ className = "", ...props }, ref) => {
  return (
    <input
      ref={ref}
      className={`w-full rounded-lg border border-[#e5e9f0] bg-white px-3 py-2 text-sm text-slate-900 placeholder:text-slate-400 focus:border-[#032b91] focus:outline-none focus:ring-2 focus:ring-[#032b91]/20 disabled:bg-slate-100 ${className}`}
      {...props}
    />
  );
});
Input.displayName = "Input";
