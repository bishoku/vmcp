package restapi

// Quota applies to the whole REST upstream. Zero disables that dimension.
type Quota struct {
	Concurrent int `json:"concurrent"`
	PerMinute  int `json:"perMinute"`
}

func (q Quota) Valid() bool {
	return q.Concurrent >= 0 && q.Concurrent <= 4096 && q.PerMinute >= 0 && q.PerMinute <= 1000000
}
