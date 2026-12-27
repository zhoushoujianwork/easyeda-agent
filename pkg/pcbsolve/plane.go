package pcbsolve

import (
	"sort"

	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbmodel"
	"github.com/zhoushoujianwork/easyeda-agent/pkg/pcbrouting"
)

// PlaneStitch records that a candidate via electrically joins its net to a
// same-net plane layer. A through via spans the whole stackup, so the contact
// is verified on every plane layer whose net matches the via.
type PlaneStitch struct {
	ViaID  string         `json:"viaId"`
	Net    string         `json:"net"`
	Layer  int            `json:"layer"`
	Region string         `json:"region"`
	At     pcbmodel.Point `json:"at"`
}

// planeStitches derives the same-net plane contacts from board geometry. The
// candidate never supplies this list; Solve records it and Check recomputes it
// from the projected board, so a wrong claim cannot serve as its own evidence.
func planeStitches(board pcbmodel.Board, routes []pcbrouting.JointCandidate) []PlaneStitch {
	planes := map[int]string{}
	for _, layer := range board.Stackup.Copper {
		if layer.Role == "plane" && layer.PlaneNet != "" {
			planes[layer.ID] = layer.PlaneNet
		}
	}
	if len(planes) == 0 {
		return nil
	}
	var out []PlaneStitch
	for _, candidate := range routes {
		for _, via := range candidate.Vias {
			for layerID, net := range planes {
				if net != via.Net || !viaSpansLayer(board, via, layerID) {
					continue
				}
				for _, region := range board.Regions {
					if region.Kind != "copper" || region.Layer != layerID || region.Net != via.Net {
						continue
					}
					if pointInCompound(via.At, regionContours(region)) {
						out = append(out, PlaneStitch{ViaID: via.ID, Net: via.Net, Layer: layerID, Region: region.ID, At: via.At})
						break
					}
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Layer != out[j].Layer {
			return out[i].Layer < out[j].Layer
		}
		if out[i].ViaID != out[j].ViaID {
			return out[i].ViaID < out[j].ViaID
		}
		return out[i].Region < out[j].Region
	})
	return out
}

// viaSpansLayer reports whether the modelled via passes through the layer. Only
// two physical spans exist: an explicit two-layer pair, or a through via that
// crosses the whole stackup.
func viaSpansLayer(board pcbmodel.Board, via pcbrouting.RouteVia, layer int) bool {
	if len(board.Stackup.Copper) > 2 {
		return true
	}
	return layer == via.From || layer == via.To
}

// isPlaneRegion marks imported plane fill. Planes are connectivity targets for
// their own net; other-net copper gets an antipad in fabrication, so a plane is
// not a solid obstacle for tracks or vias.
func isPlaneRegion(region pcbmodel.Region) bool {
	for _, rule := range region.Rules {
		if rule == "plane" {
			return true
		}
	}
	return false
}

func regionContours(region pcbmodel.Region) [][]pcbmodel.Point {
	if len(region.Contours) > 0 {
		return region.Contours
	}
	if len(region.Points) > 0 {
		return [][]pcbmodel.Point{region.Points}
	}
	return nil
}
