package web

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// workStatus answers the script that keeps a page up to date. It is small however long the
// work is.
func (s *Server) workStatus(w http.ResponseWriter, _ *http.Request) {
	st, ok := s.jobs.current()
	w.Header().Set("Content-Type", "application/json")
	if !ok {
		_, _ = w.Write([]byte("{}\n"))
		return
	}
	_ = json.NewEncoder(w).Encode(struct { // a browser that has gone is no failure
		ID       int       `json:"id"`
		Kind     kind      `json:"kind"`
		State    state     `json:"state"`
		Running  bool      `json:"running"`
		Path     string    `json:"path"`
		Line     string    `json:"line"`
		Done     int       `json:"done"`
		Total    int       `json:"total"`
		Added    int       `json:"added"`
		Failed   int       `json:"failed"`
		File     string    `json:"file"`
		Left     string    `json:"left"`
		Failures []failure `json:"failures"`
	}{st.ID, st.Kind, st.State, st.Running(), st.Path(), st.Line(), st.Done, st.Total, st.Added, st.Failed, st.File, st.Left(), st.Failures})
}

func (s *Server) stopWork(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PostFormValue("id"))
	if err != nil {
		http.Error(w, "Which work?", http.StatusBadRequest)
		return
	}
	s.jobs.stop(id)
	to := "/"
	if st, ok := s.jobs.current(); ok {
		to = st.Path()
	}
	http.Redirect(w, r, s.prefix+to, http.StatusSeeOther)
}
