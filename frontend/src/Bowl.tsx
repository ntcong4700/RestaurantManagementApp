/** The house sign: a steaming bowl of noodles. Decorative, so hidden from screen readers. */
export function Bowl() {
  return (
    <svg className="bowl" viewBox="0 0 64 64" fill="none" aria-hidden="true" focusable="false">
      <g className="steam" stroke="#ffe2a0" strokeWidth="3" strokeLinecap="round">
        <path d="M22 21c-4-5 4-8 0-14" /><path d="M32 19c-4-5 4-8 0-14" /><path d="M42 21c-4-5 4-8 0-14" />
      </g>
      <path d="m39 29 17-15M45 30l14-11" stroke="#f0c987" strokeWidth="3" strokeLinecap="round" />
      <ellipse cx="32" cy="32" rx="25" ry="7" fill="#fff3da" />
      <ellipse cx="32" cy="32.5" rx="21" ry="4.8" fill="#e08a2c" />
      <path d="M17 32c4-3 7 3 11 0s7 3 11 0" stroke="#fff0c2" strokeWidth="2" strokeLinecap="round" />
      <circle cx="42" cy="33" r="2.4" fill="#2f8f5b" /><circle cx="24" cy="34.5" r="1.8" fill="#2f8f5b" /><circle cx="36" cy="30" r="1.8" fill="#c93a22" />
      <path d="M7 33c0 13 8 22 18 24h14c10-2 18-11 18-24-5 4-14 6.5-25 6.5S12 37 7 33Z" fill="#f6b93b" />
      <path d="M12 44c6 3 13 4 20 4s14-1 20-4" stroke="#b3341b" strokeWidth="2.5" strokeLinecap="round" />
    </svg>
  )
}
