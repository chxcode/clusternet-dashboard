import { filterLabels, propagationFilters, type PropagationFilter } from './propagationFiltering';

type PropagationFilterControlsProps = {
  value: PropagationFilter;
  onChange: (value: PropagationFilter) => void;
};

export function PropagationFilterControls({ value, onChange }: PropagationFilterControlsProps) {
  return (
    <div className="pd-filter">
      <label htmlFor="target-status">按分发状态筛选</label>
      <select id="target-status" value={value} onChange={event => onChange(event.target.value as PropagationFilter)}>
        {propagationFilters.map(filter => <option key={filter} value={filter}>{filterLabels[filter]}</option>)}
      </select>
    </div>
  );
}
