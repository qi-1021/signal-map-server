package domain

import "time"

const (
	CarrierCMCC = "CMCC"
	CarrierCU   = "CU"
	CarrierCT   = "CT"
	CarrierCBN  = "CBN"
	CarrierAll  = "ALL"
)

type RAT string

const (
	RATLTE     RAT = "LTE"
	RATNRNSA   RAT = "NR_NSA"
	RATNRSA    RAT = "NR_SA"
	RATNRAll   RAT = "NR_ALL"
	RATAll     RAT = "ALL"
	RATUnknown RAT = "UNKNOWN"
)

func (r RAT) IsMapLayer() bool {
	return r == RATLTE || r == RATNRNSA || r == RATNRSA
}

type Contributor struct {
	ID                 string    `json:"contributor_id"`
	PublicKey          []byte    `json:"-"`
	KeyAlgo            string    `json:"key_algo"`
	CarrierMCCMNC      string    `json:"carrier_mccmnc"`
	SimSlot            int       `json:"sim_slot"`
	DeviceManufacturer string    `json:"device_manufacturer,omitempty"`
	DeviceModel        string    `json:"device_model,omitempty"`
	AppVersion         string    `json:"app_version,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	LastSeenAt         time.Time `json:"last_seen_at"`
}

type Signal struct {
	RSRPDBm     *int     `json:"rsrp_dbm,omitempty"`
	RSRQDB      *float64 `json:"rsrq_db,omitempty"`
	SINRDB      *float64 `json:"sinr_db,omitempty"`
	SignalLevel *int     `json:"level,omitempty"`
}

type ProbeResult struct {
	Target  string   `json:"target"`
	Kind    string   `json:"kind"`
	Bytes   int64    `json:"bytes,omitempty"`
	Ms      *float64 `json:"ms,omitempty"`
	Mbps    *float64 `json:"mbps,omitempty"`
	LossPct *float64 `json:"loss_pct,omitempty"`
	OK      bool     `json:"ok"`
	Error   string   `json:"error,omitempty"`
}

type Flags struct {
	VPN         bool  `json:"vpn,omitempty"`
	Moving      bool  `json:"moving,omitempty"`
	Transition  bool  `json:"transition,omitempty"`
	LowAccuracy bool  `json:"low_accuracy,omitempty"`
	InternetOK  *bool `json:"internet_ok,omitempty"`
}

type Observation struct {
	ObsID         string        `json:"obs_id"`
	CapturedAt    time.Time     `json:"captured_at"`
	H3R9          string        `json:"h3_r9"`
	AccuracyM     *float64      `json:"accuracy_m,omitempty"`
	HomeMCCMNC    string        `json:"home_mccmnc"`
	ServingPLMN   string        `json:"serving_plmn,omitempty"`
	Carrier       string        `json:"carrier"`
	RAT           RAT           `json:"rat"`
	Band          string        `json:"band,omitempty"`
	Signal        Signal        `json:"signal,omitempty"`
	Probes        []ProbeResult `json:"probes"`
	DataUsedBytes int64         `json:"data_used_bytes,omitempty"`
	Flags         Flags         `json:"flags,omitempty"`
	ScoreVersion  string        `json:"score_version,omitempty"`
	Score         float64       `json:"score,omitempty"`
	ReceivedAt    time.Time     `json:"received_at,omitempty"`
}

type CellContribution struct {
	ContributorID string
	H3R9          string
	Carrier       string
	RAT           RAT
	ObsID         string
	CapturedAt    time.Time
	Score         float64
	ScoreVersion  string
	DownMbps      *float64
	UpMbps        *float64
	LatencyMS     *float64
	JitterMS      *float64
	LossPct       *float64
	RSRPDBm       *int
	Confidence    float64
	UpdatedAt     time.Time
}

type CellAggregate struct {
	H3R9           string    `json:"h3"`
	Carrier        string    `json:"carrier"`
	RAT            RAT       `json:"rat"`
	Latitude       float64   `json:"lat"`
	Longitude      float64   `json:"lng"`
	N              int       `json:"n"`
	ContributorN   int       `json:"contributor_n"`
	Score          float64   `json:"score"`
	ScoreP10       float64   `json:"score_p10"`
	ScoreP90       float64   `json:"score_p90"`
	DownMbps       *float64  `json:"down_mbps,omitempty"`
	UpMbps         *float64  `json:"up_mbps,omitempty"`
	LatencyMS      *float64  `json:"latency_ms,omitempty"`
	JitterMS       *float64  `json:"jitter_ms,omitempty"`
	LossPct        *float64  `json:"loss_pct,omitempty"`
	RSRPDBm        *int      `json:"rsrp_dbm,omitempty"`
	Confidence     float64   `json:"confidence"`
	LastCapturedAt time.Time `json:"last_captured_at"`
}

type IngestResult struct {
	Accepted   int `json:"accepted"`
	Superseded int `json:"superseded"`
	Rejected   int `json:"rejected"`
}

type MapFilter struct {
	Carrier    string
	RAT        RAT
	WindowDays int
	MinN       int
}
