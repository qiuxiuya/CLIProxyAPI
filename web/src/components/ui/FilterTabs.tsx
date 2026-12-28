import { IconFilterAll } from './icons';
import styles from './FilterTabs.module.scss';

export interface FilterTabItem {
  id: string;
  label: string;
  icon?: string;
  count?: number;
}

interface FilterTabsProps {
  items: FilterTabItem[];
  value: string;
  onChange: (id: string) => void;
  ariaLabel?: string;
  className?: string;
}

export function FilterTabs({
  items,
  value,
  onChange,
  ariaLabel,
  className,
}: FilterTabsProps) {
  return (
    <div
      className={className ? `${styles.filterTabs} ${className}` : styles.filterTabs}
      role="tablist"
      aria-label={ariaLabel}
    >
      {items.map((item) => {
        const isActive = value === item.id;
        return (
          <button
            key={item.id}
            type="button"
            role="tab"
            aria-selected={isActive}
            className={`${styles.filterTab} ${isActive ? styles.filterTabActive : ''}`}
            onClick={() => onChange(item.id)}
          >
            <span className={styles.filterTabIconWrap}>
              {item.icon ? (
                <img src={item.icon} alt="" className={styles.filterTabIcon} />
              ) : item.id === 'all' ? (
                <IconFilterAll size={16} className={styles.filterAllIcon} />
              ) : (
                <span className={styles.filterTabIconFallback}>
                  {item.label.slice(0, 1).toUpperCase()}
                </span>
              )}
            </span>
            <span className={styles.filterTabText}>{item.label}</span>
            {item.count !== undefined && (
              <span className={styles.filterTabCount}>{item.count}</span>
            )}
          </button>
        );
      })}
    </div>
  );
}
