import type { DocGraph } from "@big-boi/schema";
import { useMemo, useState } from "react";

export interface GraphViewProps {
  readonly graph: DocGraph;
}

interface PositionedNode {
  readonly id: string;
  readonly slug: string;
  readonly title: string;
  readonly x: number;
  readonly y: number;
}

export function GraphView(props: GraphViewProps) {
  const [hoveredId, setHoveredId] = useState<string | null>(null);

  const layout = useMemo(() => {
    const count = Math.max(1, props.graph.nodes.length);
    const radius = 120;
    const cx = 200;
    const cy = 160;
    const positions = new Map<string, PositionedNode>();

    const nodes: PositionedNode[] = props.graph.nodes.map((node, index) => {
      const angle = (2 * Math.PI * index) / count - Math.PI / 2;

      const positioned: PositionedNode = {
        id: node.id,
        slug: node.slug,
        title: node.title,
        x: count === 1 ? cx : cx + radius * Math.cos(angle),
        y: count === 1 ? cy : cy + radius * Math.sin(angle),
      };

      positions.set(node.id, positioned);

      return positioned;
    });

    return { nodes, positions };
  }, [props.graph.nodes]);

  return (
    <div className="rounded-lg border border-border bg-card p-4 shadow-md">
      <div className="mb-2 flex items-center justify-between text-xs text-muted-foreground">
        <span>Knowledge Graph ({String(props.graph.nodes.length)} notes)</span>
        <span>Click any node to open</span>
      </div>
      <svg viewBox="0 0 400 320" className="h-72 w-full rounded border border-border bg-popover">
        {props.graph.edges.map((edge) => {
          const from = layout.positions.get(edge.source);
          const to = layout.positions.get(edge.target);

          if (from === undefined || to === undefined) {
            return null;
          }

          const highlighted = hoveredId === from.id || hoveredId === to.id;

          return (
            <line
              key={`${edge.source}-${edge.target}`}
              x1={from.x}
              y1={from.y}
              x2={to.x}
              y2={to.y}
              stroke={highlighted ? "var(--primary)" : "var(--border)"}
              strokeWidth={highlighted ? 2 : 1.2}
            />
          );
        })}

        {layout.nodes.map((node) => {
          const isHovered = hoveredId === node.id;

          return (
            <a key={node.id} href={`/docs/${node.slug}`}>
              <g
                onMouseEnter={() => setHoveredId(node.id)}
                onMouseLeave={() => setHoveredId(null)}
                className="cursor-pointer"
              >
                <circle
                  cx={node.x}
                  cy={node.y}
                  r={isHovered ? 8 : 6}
                  fill={isHovered ? "var(--primary)" : "var(--secondary)"}
                />
                <text
                  x={node.x}
                  y={node.y + 18}
                  textAnchor="middle"
                  fill={isHovered ? "var(--primary)" : "var(--input)"}
                  fontSize="10"
                >
                  {node.title.slice(0, 22)}
                </text>
              </g>
            </a>
          );
        })}
      </svg>
    </div>
  );
}
