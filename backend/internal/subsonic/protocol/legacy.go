package protocol

type Indexes struct {
	Artists
	LastModified int64 `xml:"lastModified,attr" json:"lastModified"`
}

type AlbumChild struct {
	Album
	Title      string `xml:"title,attr" json:"title"`
	AlbumTitle string `xml:"album,attr" json:"album"`
	Parent     string `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	IsDir      bool   `xml:"isDir,attr" json:"isDir"`
}

type DirectoryChild interface{ directoryChild() }

func (AlbumChild) directoryChild() {}
func (Song) directoryChild()       {}

type Directory struct {
	ID       string           `xml:"id,attr" json:"id"`
	Name     string           `xml:"name,attr" json:"name"`
	Parent   string           `xml:"parent,attr,omitempty" json:"parent,omitempty"`
	Children []DirectoryChild `xml:"child" json:"child"`
}

type LegacyAlbumList struct {
	Albums []AlbumChild `xml:"album" json:"album"`
}

type LegacySearchResult struct {
	Artists []Artist     `xml:"artist" json:"artist"`
	Albums  []AlbumChild `xml:"album" json:"album"`
	Songs   []Song       `xml:"song" json:"song"`
}

type ScanStatus struct {
	Scanning bool  `xml:"scanning,attr" json:"scanning"`
	Count    int64 `xml:"count,attr" json:"count"`
}
