/** Line icons in the weight of the iPhone's own. Decorative: the control around them carries the name. */
const paths = {
  tables: 'M3 9.5h18M5 9.5 4 5.5h16l-1 4M7 9.5 5.5 19M17 9.5 18.5 19M6.5 14h11',
  bills: 'M6 3.5h12v17l-2-1.5-2 1.5-2-1.5-2 1.5-2-1.5-2 1.5zM9 8.5h6M9 12.5h6',
  menu: 'M7 3v7a2.5 2.5 0 0 1-5 0V3M4.5 3v18M17 21v-7h-3V8c0-3 1.5-5 3-5zM17 3v11',
  manage: 'M4 4h6.5v6.5H4zM13.5 4H20v6.5h-6.5zM4 13.5h6.5V20H4zM16.75 13.5V20M13.5 16.75H20',
  staff: 'M9 11a3.5 3.5 0 1 0 0-7 3.5 3.5 0 0 0 0 7zM2.5 20c0-4 2.5-6 6.5-6s6.5 2 6.5 6M16 4.5a3.25 3.25 0 0 1 0 6M18 14.5c2.25.75 3.5 2.5 3.5 5.5',
  revenue: 'M4 20v-6h3.5v6zM10.25 20V9h3.5v11zM16.5 20V4H20v16z',
  back: 'M15 4.5 7.5 12l7.5 7.5',
  close: 'm6 6 12 12M18 6 6 18',
}
export type IconName = keyof typeof paths
export function Icon({ name }: { name: IconName }) {
  return (
    <svg className="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" focusable="false">
      <path d={paths[name]} />
    </svg>
  )
}
