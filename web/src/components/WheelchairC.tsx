// The "C" of the Artex-CP logo, drawn as a person in a wheelchair: the big wheel is the letter's
// open arc, with the rider, seat, footrest and a small front wheel. Uses the text colour.
export function WheelchairC({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} role="img" aria-label="C" fill="none" stroke="currentColor"
      strokeWidth="3" strokeLinecap="round" strokeLinejoin="round">
      {/* big wheel, open to the right like a C */}
      <path d="M16.4 12.2A7 7 0 1 0 16.4 21.8" />
      {/* rider: head, back, thigh, shin and foot */}
      <circle cx="9.6" cy="2.9" r="2.3" fill="currentColor" stroke="none" />
      <path d="M9.4 6.2 9 12.2h6.2l1.6 5.6h2.6" strokeWidth="2.6" />
      {/* small front wheel */}
      <circle cx="20.4" cy="21" r="1.5" strokeWidth="2" />
    </svg>
  )
}
