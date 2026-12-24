package pcbsolve

// laneSlicePool is a bounded, GC-stable channel pool of typed slice backings.
// get returns a len-0 slice with at least the requested capacity; callers
// reslice and overwrite the entries they use. Buffers with capacity above
// maxCap are not retained so one unusually large plan cannot pin an oversized
// backing array. Pointer-bearing element types set clearOnPut so recycled
// buffers do not keep old object references alive.
type laneSlicePool[T any] struct {
	ch         chan []T
	maxCap     int
	clearOnPut bool
}

func newLaneSlicePool[T any](count, maxCap int, clearOnPut bool) *laneSlicePool[T] {
	if count <= 0 {
		count = 1
	}
	return &laneSlicePool[T]{
		ch:         make(chan []T, count),
		maxCap:     maxCap,
		clearOnPut: clearOnPut,
	}
}

func (p *laneSlicePool[T]) get(capacity int) []T {
	if capacity < 0 {
		capacity = 0
	}
	if p != nil {
		var skipped [64][]T
		n := 0
		for n < len(skipped) {
			select {
			case buf := <-p.ch:
				if cap(buf) >= capacity {
					for i := 0; i < n; i++ {
						select {
						case p.ch <- skipped[i][:0]:
						default:
						}
					}
					return buf[:0]
				}
				skipped[n] = buf
				n++
			default:
				for i := 0; i < n; i++ {
					select {
					case p.ch <- skipped[i][:0]:
					default:
					}
				}
				return make([]T, 0, capacity)
			}
		}
		for i := 0; i < n; i++ {
			select {
			case p.ch <- skipped[i][:0]:
			default:
			}
		}
	}
	return make([]T, 0, capacity)
}

func (p *laneSlicePool[T]) put(buf []T) {
	if p == nil || cap(buf) == 0 {
		return
	}
	if p.maxCap > 0 && cap(buf) > p.maxCap {
		return
	}
	if p.clearOnPut {
		clear(buf[:cap(buf)])
	}
	select {
	case p.ch <- buf[:0]:
	default:
	}
}
