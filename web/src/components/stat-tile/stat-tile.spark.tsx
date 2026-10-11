// Stand-in for chart-container's Sparkline (not built yet): the specimen's own svg, role="img".
const SPARKS = {
  requests: {
    label: "7 day trend: low 1.02, high 1.2, latest 1.2",
    pts: "2.0 21.0 L17.3 15.0 L32.7 18.0 L48.0 10.0 L63.3 4.0 L78.7 11.0 L94.0 3.0",
    dot: [94.0, 3.0],
  },
  hit: {
    label: "7 day trend: low 93.1, high 94.9, latest 94.1",
    pts: "2.0 21.0 L17.3 14.0 L32.7 17.0 L48.0 8.0 L63.3 3.0 L78.7 10.0 L94.0 11.0",
    dot: [94.0, 11.0],
  },
  blocked: {
    label: "7 day trend: low 29, high 40, latest 37",
    pts: "2.0 17.7 L17.3 12.8 L32.7 21.0 L48.0 3.0 L63.3 9.5 L78.7 14.5 L94.0 7.9",
    dot: [94.0, 7.9],
  },
  quarantined: {
    label: "7 day trend: low 2, high 6, latest 5",
    pts: "2.0 21.0 L17.3 16.5 L32.7 16.5 L48.0 7.5 L63.3 12.0 L78.7 3.0 L94.0 7.5",
    dot: [94.0, 7.5],
  },
};
export function SparkStandIn({ kind }: { kind: keyof typeof SPARKS }) {
  const s = SPARKS[kind];
  const [cx, cy] = s.dot;
  return (
    <svg
      viewBox="0 0 96 24"
      width="96"
      height="24"
      role="img"
      aria-label={s.label}
      className="block overflow-visible"
    >
      <path
        d={`M${s.pts} L94.0 24 L2.0 24 Z`}
        style={{ fill: "var(--brand)", fillOpacity: 0.12 }}
      />
      <path
        d={`M${s.pts}`}
        style={{
          fill: "none",
          stroke: "var(--brand)",
          strokeWidth: 1.5,
          strokeLinejoin: "round",
          strokeLinecap: "round",
        }}
      />
      <circle cx={cx} cy={cy} r="1.5" style={{ fill: "var(--brand)" }} />
    </svg>
  );
}
