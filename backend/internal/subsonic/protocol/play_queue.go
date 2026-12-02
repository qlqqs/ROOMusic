package protocol

type PlayQueue struct {
	Username     string `xml:"username,attr" json:"username"`
	Changed      string `xml:"changed,attr" json:"changed"`
	ChangedBy    string `xml:"changedBy,attr" json:"changedBy"`
	Current      string `xml:"current,attr,omitempty" json:"current,omitempty"`
	CurrentIndex *int   `xml:"currentIndex,attr,omitempty" json:"currentIndex,omitempty"`
	Position     int64  `xml:"position,attr" json:"position"`
	Entries      []Song `xml:"entry" json:"entry"`
}
