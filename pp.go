package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	listenAddr     = "0.0.0.0:5000"
	dataFile       = "users.json"
	worldMinCoord  = 100
	worldMaxCoord  = 1900
	minBaseSpacing = 45

	// ====== إعدادات السفينة ======
	ShipStateNone     = ""
	ShipStateBuilding = "building"
	ShipStateReady    = "ready"

	ShipDefaultMaxHP = 100.0
	BaseDefaultMaxHP = 1000.0
	BuildDurationMs  = 4 * 60 * 60 * 1000 // 4 ساعات
	ShipSpawnOffset  = 5.0                // جنب القاعدة

	MaxBuildBatch   = 4
	PearlPerShip    = 120
	FuelPerShip     = 35
	SpeedupPearlPer = 250

	MarchSpeedUnitsPerSec = 14.0
	SpyDurationMs         = 12 * 1000

	ShipMaxSpeed = 3.0 // وحدة/ثانية
	ShipAccel    = 1.6
	ShipDecel    = 2.6
	ShipTurnRate = 0.75 // راديان/ثانية
	ShipTickMs   = 100

	// رتب الحلف
	RoleLeader    = "leader"
	RoleGeneral   = "general"
	RoleDeputy    = "deputy"
	RoleCertified = "certified"
	RoleAdvanced  = "advanced"
	RoleMember    = "member"

	MaxTechLevel         = 5
	MaxPersonalTechLevel = 10
	MaxIntelAgents       = 4

	IntelSalaryBasePearls   = 1680
	IntelSalaryIntervalMs   = int64(12 * 60 * 60 * 1000)
	GeneralSalaryBasePearls = 68000
	GeneralSalaryIntervalMs = int64(3 * 24 * 60 * 60 * 1000)
	SpyCaptureDurationMs    = int64(5 * 24 * 60 * 60 * 1000)

	MaxVideoUploadBytes = int64(150 * 1024 * 1024) // 150 MB
	MaxVideoTitleRunes  = 155
	ShortMaxDurationSec = 66.0
)

var allianceTagRegex = regexp.MustCompile(`^[A-Z0-9]{3}$`)

type ShipState struct {
	State    string  `json:"state"`
	BuildEnd int64   `json:"buildEnd"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	TargetX  float64 `json:"targetX"`
	TargetY  float64 `json:"targetY"`
	Heading  float64 `json:"heading"`
	Speed    float64 `json:"speed"`
	HP       float64 `json:"hp"`
	MaxHP    float64 `json:"maxHp"`
}

type CombatEvent struct {
	ID         string  `json:"id"`
	Type       string  `json:"type"` // "hit" | "destroyed" | "base_hit" | "base_destroyed"
	AttackerID string  `json:"attackerId"`
	TargetID   string  `json:"targetId"`
	TargetName string  `json:"targetName"`
	HP         float64 `json:"hp"`
	Timestamp  int64   `json:"timestamp"`
}

type MailActionButton struct {
	Enabled bool   `json:"enabled"`
	Label   string `json:"label"`
	URL     string `json:"url"`
	Color   string `json:"color"`
}

type SystemMailItem struct {
	ID           string           `json:"id"`
	Category     string           `json:"category"` // "system" | "wars" | "resources"
	Outcome      string           `json:"outcome"`  // "win" | "lose" | ""
	Title        string           `json:"title"`
	Sender       string           `json:"sender"`
	Time         string           `json:"time"`
	Coords       string           `json:"coords"`
	Unread       bool             `json:"unread"`
	Fav          bool             `json:"fav"`
	BodyHTML     string           `json:"bodyHtml"`
	BodyPlain    string           `json:"bodyPlain"`
	ActionBtn    MailActionButton `json:"actionBtn"`
	SpyCaptureID string           `json:"spyCaptureId,omitempty"`
	SpyOrderID   string           `json:"spyOrderId,omitempty"`
	MailKind     string           `json:"mailKind,omitempty"` // "spy_captured" | "ransom_demand" | "intel_order" | "intel_alert" | ""
}

type PersonalTechLevels struct {
	SecurityLevel int `json:"securityLevel"`
	IntelLevel    int `json:"intelLevel"`
	MilitaryLevel int `json:"militaryLevel"`
	EconomyLevel  int `json:"economyLevel"`
}

type PlayerState struct {
	Level           int              `json:"level"`
	XP              int              `json:"xp"`
	XPMax           int              `json:"xpMax"`
	Steel           float64          `json:"steel"`
	Fuel            float64          `json:"fuel"`
	Gems            int              `json:"gems"`
	Pearls          int              `json:"pearls"`
	MailUnread      int              `json:"mailUnread"`
	QuestsDone      int              `json:"questsDone"`
	BaseX           int              `json:"baseX"`
	BaseY           int              `json:"baseY"`
	BaseHP          float64          `json:"baseHp"`
	BaseMaxHP       float64          `json:"baseMaxHp"`
	BurningUntil    int64            `json:"burningUntil"`
	BaseSkin        string           `json:"baseSkin"`
	ShipCount       int              `json:"shipCount"`
	BuildBatchCount int              `json:"buildBatchCount"`
	ShipsBuilt      int              `json:"shipsBuilt"`
	ShipsLost       int              `json:"shipsLost"`
	WarsCount       int              `json:"warsCount"`
	AllianceID      string           `json:"allianceId"`
	AllianceTag     string           `json:"allianceTag"`
	AllianceName    string           `json:"allianceName"`
	Banned             bool               `json:"banned"`
	BanReason          string             `json:"banReason"`
	AvatarURL          string             `json:"avatarUrl"`
	VideoRulesAccepted bool               `json:"videoRulesAccepted"`
	FollowingIDs       []string           `json:"followingIds"`
	FollowerIDs        []string           `json:"followerIds"`
	PersonalTechs      PersonalTechLevels `json:"personalTechs"`
	LastGeneralPay  int64              `json:"lastGeneralPay"`
	Ship            ShipState          `json:"ship"`
	SystemMail      []SystemMailItem   `json:"systemMail"`
}

type UserRecord struct {
	ID           string      `json:"id"`
	Username     string      `json:"username"`
	PasswordHash string      `json:"passwordHash"`
	CreatedAt    string      `json:"createdAt"`
	LastLogin    string      `json:"lastLogin"`
	State        PlayerState `json:"state"`
}

type AllianceTechLevels struct {
	RallySpeed   int `json:"rallySpeed"`
	BuildSpeed   int `json:"buildSpeed"`
	BattleCost   int `json:"battleCost"`
	BuildCost    int `json:"buildCost"`
	SoloSpeed    int `json:"soloSpeed"`
	IntelStealth int `json:"intelStealth"`
}

type IntelAgentRecord struct {
	UserID       string `json:"userId"`
	AssignedAt   int64  `json:"assignedAt"`
	LastSalaryAt int64  `json:"lastSalaryAt"`
	IsChief      bool   `json:"isChief"`
}

type CapturedSpy struct {
	ID                   string `json:"id"`
	AttackerID           string `json:"attackerId"`
	AttackerName         string `json:"attackerName"`
	AttackerAllianceID   string `json:"attackerAllianceId"`
	AttackerAllianceName string `json:"attackerAllianceName"`
	TargetID             string `json:"targetId"`
	TargetName           string `json:"targetName"`
	CapturedAt           int64  `json:"capturedAt"`
	ReleaseAt            int64  `json:"releaseAt"`
	Released             bool   `json:"released"`
	RansomRequested      bool   `json:"ransomRequested"`
	RansomAmount         int    `json:"ransomAmount"`
	RansomPaid           bool   `json:"ransomPaid"`
	Scenario             string `json:"scenario"`
}

type SpyOrder struct {
	ID            string `json:"id"`
	AllianceID    string `json:"allianceId"`
	LeaderID      string `json:"leaderId"`
	LeaderName    string `json:"leaderName"`
	InformantID   string `json:"informantId"`
	InformantName string `json:"informantName"`
	TargetID      string `json:"targetId"`
	TargetName    string `json:"targetName"`
	Note          string `json:"note"`
	Distance      float64 `json:"distance"`
	FuelCost      int    `json:"fuelCost"`
	PearlCost     int    `json:"pearlCost"`
	Commission    int    `json:"commission"`
	Status        string `json:"status"` // "pending" | "accepted" | "rejected"
	RejectReason  string `json:"rejectReason,omitempty"`
	CreatedAt     int64  `json:"createdAt"`
	RespondedAt   int64  `json:"respondedAt,omitempty"`
}

type IntelRally struct {
	ID               string   `json:"id"`
	AllianceID       string   `json:"allianceId"`
	InitiatorID      string   `json:"initiatorId"`
	InitiatorName    string   `json:"initiatorName"`
	ChiefBaseX       int      `json:"chiefBaseX"`
	ChiefBaseY       int      `json:"chiefBaseY"`
	TargetID         string   `json:"targetId"`
	TargetName       string   `json:"targetName"`
	TargetX          int      `json:"targetX"`
	TargetY          int      `json:"targetY"`
	ParticipantIDs   []string `json:"participantIds"`
	ParticipantNames []string `json:"participantNames"`
	GatherAt         int64    `json:"gatherAt"`
	CompleteAt       int64    `json:"completeAt"`
	Completed        bool     `json:"completed"`
}

type AllianceTechUpgrade struct {
	TechKey     string `json:"techKey"`
	TargetLevel int    `json:"targetLevel"`
	StartedAt   int64  `json:"startedAt"`
	EndAt       int64  `json:"endAt"`
	StartedBy   string `json:"startedBy"`
}

type AllianceDonation struct {
	ID        string `json:"id"`
	UserID    string `json:"userId"`
	Username  string `json:"username"`
	Amount    int    `json:"amount"`
	Timestamp string `json:"timestamp"`
}

type AllianceWarLog struct {
	ID               string `json:"id"`
	AttackerID       string `json:"attackerId"`
	AttackerName     string `json:"attackerName"`
	AttackerCoords   string `json:"attackerCoords"`
	AttackerOutcome  string `json:"attackerOutcome"` // "win" | "lose"
	DefenderID       string `json:"defenderId"`
	DefenderName     string `json:"defenderName"`
	DefenderCoords   string `json:"defenderCoords"`
	DefenderOutcome  string `json:"defenderOutcome"` // "win" | "lose"
	IsRally          bool   `json:"isRally"`
	ExecutedAt       string `json:"executedAt"`
	TimestampMs      int64  `json:"timestampMs"`
}

type Alliance struct {
	ID             string               `json:"id"`
	Name           string               `json:"name"`
	Tag            string               `json:"tag"`
	Description    string               `json:"description"`
	LeaderID       string               `json:"leaderId"`
	LeaderName     string               `json:"leaderName"`
	MemberIDs      []string                    `json:"memberIds"`
	MemberRoles    map[string]string           `json:"memberRoles"`
	IntelAgents    map[string]IntelAgentRecord `json:"intelAgents"`
	TreasuryPearls int                         `json:"treasuryPearls"`
	SalariesFrozen bool                        `json:"salariesFrozen"`
	SalaryDebts    map[string]int              `json:"salaryDebts"`
	Techs          AllianceTechLevels   `json:"techs"`
	ActiveUpgrade  *AllianceTechUpgrade `json:"activeUpgrade"`
	Donations      []AllianceDonation   `json:"donations"`
	DonationTotals map[string]int       `json:"donationTotals"`
	WarLogs        []AllianceWarLog     `json:"warLogs"`
	CreatedAt      string               `json:"createdAt"`
}

type AllianceInvite struct {
	ID           string `json:"id"`
	AllianceID   string `json:"allianceId"`
	AllianceName string `json:"allianceName"`
	AllianceTag  string `json:"allianceTag"`
	MemberCount  int    `json:"memberCount"`
	InviterID    string `json:"inviterId"`
	InviterName  string `json:"inviterName"`
	TargetID     string `json:"targetId"`
	CreatedAt    int64  `json:"createdAt"`
}

type Reinforcement struct {
	ID          string `json:"id"`
	OwnerID     string `json:"ownerId"`
	OwnerName   string `json:"ownerName"`
	AllianceTag string `json:"allianceTag"`
	TargetID    string `json:"targetId"`
	ShipCount   int    `json:"shipCount"`
	ArrivedAt   int64  `json:"arrivedAt"`
}

type DirectMessage struct {
	ID        string `json:"id"`
	FromID    string `json:"fromId"`
	FromName  string `json:"fromName"`
	ToID      string `json:"toId"`
	ToName    string `json:"toName"`
	Text      string `json:"text"`
	Timestamp int64  `json:"timestamp"`
	TimeStr   string `json:"timeStr"`
}

type PlayerReport struct {
	ID           string `json:"id"`
	TargetID     string `json:"targetId"`
	TargetName   string `json:"targetName"`
	ReporterID   string `json:"reporterId"`
	ReporterName string `json:"reporterName"`
	MessageID    string `json:"messageId"`
	MessageText  string `json:"messageText"`
	Reason       string `json:"reason"`
	Timestamp    string `json:"timestamp"`
}

type SpyMission struct {
	ID            string `json:"id"`
	AttackerID    string `json:"attackerId"`
	AttackerName  string `json:"attackerName"`
	TargetID      string `json:"targetId"`
	TargetName    string `json:"targetName"`
	ReportToID    string `json:"reportToId,omitempty"`
	IsIntelAgent  bool   `json:"isIntelAgent,omitempty"`
	StartTime     int64  `json:"startTime"`
	CompleteAt    int64  `json:"completeAt"`
	Completed     bool   `json:"completed"`
}

type MarchContribution struct {
	UserID      string `json:"userId"`
	Username    string `json:"username"`
	AllianceTag string `json:"allianceTag"`
	ShipCount   int    `json:"shipCount"`
	FromX       int    `json:"fromX"`
	FromY       int    `json:"fromY"`
}

type March struct {
	ID             string              `json:"id"`
	Kind           string              `json:"kind"` // "solo_attack" | "rally_join" | "rally_attack" | "return" | "reinforce"
	OwnerID        string              `json:"ownerId"`
	OwnerName      string              `json:"ownerName"`
	AllianceID     string              `json:"allianceId"`
	AllianceTag    string              `json:"allianceTag"`
	RallyID        string              `json:"rallyId"`
	FromX          float64             `json:"fromX"`
	FromY          float64             `json:"fromY"`
	ToX            float64             `json:"toX"`
	ToY            float64             `json:"toY"`
	TargetUserID   string              `json:"targetUserId"`
	TargetUsername string              `json:"targetUsername"`
	ShipCount      int                 `json:"shipCount"`
	Contributors   []MarchContribution `json:"contributors"`
	StartTime      int64               `json:"startTime"`
	ArriveTime     int64               `json:"arriveTime"`
	Status         string              `json:"status"` // "moving" | "battling" | "done"
}

type RallyParticipant struct {
	UserID      string `json:"userId"`
	Username    string `json:"username"`
	AllianceTag string `json:"allianceTag"`
	ShipCount   int    `json:"shipCount"`
	Status      string `json:"status"` // "en_route" | "arrived"
	ArriveAt    int64  `json:"arriveAt"`
	FromX       int    `json:"fromX"`
	FromY       int    `json:"fromY"`
}

type Rally struct {
	ID           string             `json:"id"`
	AllianceID   string             `json:"allianceId"`
	LeaderID     string             `json:"leaderId"`
	LeaderName   string             `json:"leaderName"`
	LeaderTag    string             `json:"leaderTag"`
	BaseX        int                `json:"baseX"`
	BaseY        int                `json:"baseY"`
	TargetID     string             `json:"targetId"`
	TargetName   string             `json:"targetName"`
	TargetX      int                `json:"targetX"`
	TargetY      int                `json:"targetY"`
	DurationMin  int                `json:"durationMin"`
	CreatedAt    int64              `json:"createdAt"`
	LaunchAt     int64              `json:"launchAt"`
	Launched     bool               `json:"launched"`
	Participants []RallyParticipant `json:"participants"`
}

type ActiveBaseBattle struct {
	ID             string              `json:"id"`
	AttackerID     string              `json:"attackerId"`
	AttackerName   string              `json:"attackerName"`
	AttackerX      int                 `json:"attackerX"`
	AttackerY      int                 `json:"attackerY"`
	TargetID       string              `json:"targetId"`
	TargetName     string              `json:"targetName"`
	IsRally        bool                `json:"isRally"`
	AllianceID     string              `json:"allianceId"`
	AllianceTag    string              `json:"allianceTag"`
	Contributors   []MarchContribution `json:"contributors"`
	AttackerShips  int                 `json:"attackerShips"`
	StartTime      int64               `json:"startTime"`
	EndTime        int64               `json:"endTime"`
	LastTickTime   int64               `json:"lastTickTime"`
	InitialDefShip int                 `json:"initialDefShip"`
	InitialAttShip int                 `json:"initialAttShip"`
}

type PublicBase struct {
	ID           string  `json:"id"`
	Username     string  `json:"username"`
	Level        int     `json:"level"`
	BaseX        int     `json:"baseX"`
	BaseY        int     `json:"baseY"`
	BaseHP       float64 `json:"baseHp"`
	BaseMaxHP    float64 `json:"baseMaxHp"`
	BaseSkin     string  `json:"baseSkin"`
	BurningUntil int64   `json:"burningUntil"`
	AllianceID   string  `json:"allianceId"`
	AllianceTag  string  `json:"allianceTag"`
}


type AdminUserSummary struct {
	ID          string         `json:"id"`
	Username    string         `json:"username"`
	CreatedAt   string         `json:"createdAt"`
	LastLogin   string         `json:"lastLogin"`
	Level       int            `json:"level"`
	BaseX       int            `json:"baseX"`
	BaseY       int            `json:"baseY"`
	Banned      bool           `json:"banned"`
	BanReason   string         `json:"banReason"`
	MailCount   int            `json:"mailCount"`
	ReportCount int            `json:"reportCount"`
	Reports     []PlayerReport `json:"reports"`
}

type VideoComment struct {
	ID        string `json:"id"`
	VideoID   string `json:"videoId"`
	UserID    string `json:"userId"`
	Username  string `json:"username"`
	AvatarURL string `json:"avatarUrl"`
	IsCreator bool   `json:"isCreator"`
	Text      string `json:"text"`
	ParentID  string `json:"parentId,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	TimeStr   string `json:"timeStr"`
}

type VideoItem struct {
	ID           string         `json:"id"`
	AuthorID     string         `json:"authorId"`
	AuthorName   string         `json:"authorName"`
	AuthorAvatar string         `json:"authorAvatar"`
	Title        string         `json:"title"`
	Visibility   string         `json:"visibility"` // "public" | "private" | "followers"
	DurationSec  float64        `json:"durationSec"`
	IsShort      bool           `json:"isShort"`
	ThumbURL     string         `json:"thumbUrl"`
	OriginalURL  string         `json:"originalUrl"`
	MediumURL    string         `json:"mediumUrl"`
	LowURL       string         `json:"lowUrl"`
	ViewsCount   int            `json:"viewsCount"`
	ViewedBy     []string       `json:"viewedBy"`
	LikedBy      []string       `json:"likedBy"`
	DislikedBy   []string       `json:"dislikedBy"`
	Comments     []VideoComment `json:"comments"`
	CreatedAt    int64          `json:"createdAt"`
	DateStr      string         `json:"dateStr"`
}

type VideoNotification struct {
	ID          string `json:"id"`
	RecipientID string `json:"recipientId"`
	ActorID     string `json:"actorId"`
	ActorName   string `json:"actorName"`
	ActorAvatar string `json:"actorAvatar"`
	VideoID     string `json:"videoId"`
	VideoTitle  string `json:"videoTitle"`
	IsShort     bool   `json:"isShort"`
	CommentID   string `json:"commentId"`
	ReplyText   string `json:"replyText"`
	Read        bool   `json:"read"`
	CreatedAt   int64  `json:"createdAt"`
	TimeStr     string `json:"timeStr"`
}

type VideoReport struct {
	ID           string `json:"id"`
	VideoID      string `json:"videoId"`
	VideoTitle   string `json:"videoTitle"`
	AuthorID     string `json:"authorId"`
	AuthorName   string `json:"authorName"`
	ReporterID   string `json:"reporterId"`
	ReporterName string `json:"reporterName"`
	Reason       string `json:"reason"`
	Timestamp    string `json:"timestamp"`
}

type AllianceChatMessage struct {
	ID         string `json:"id"`
	AllianceID string `json:"allianceId"`
	UserID     string `json:"userId"`
	Username   string `json:"username"`
	AvatarURL  string `json:"avatarUrl"`
	Role       string `json:"role"`
	Text       string `json:"text"`
	CreatedAt  int64  `json:"createdAt"`
	TimeStr    string `json:"timeStr"`
}

type Store struct {
	mu                 sync.RWMutex
	Users              []UserRecord          `json:"users"`
	Alliances       []Alliance         `json:"alliances"`
	AllianceInvites []AllianceInvite   `json:"allianceInvites"`
	Reinforcements  []Reinforcement    `json:"reinforcements"`
	Messages        []DirectMessage    `json:"messages"`
	Reports         []PlayerReport     `json:"reports"`
	SpyMissions     []SpyMission       `json:"spyMissions"`
	CapturedSpies   []CapturedSpy      `json:"capturedSpies"`
	SpyOrders       []SpyOrder         `json:"spyOrders"`
	IntelRallies    []IntelRally       `json:"intelRallies"`
	Marches         []March            `json:"marches"`
	Rallies         []Rally            `json:"rallies"`
	Battles            []ActiveBaseBattle    `json:"battles"`
	Videos             []VideoItem           `json:"videos"`
	VideoNotifications []VideoNotification   `json:"videoNotifications"`
	VideoReports       []VideoReport         `json:"videoReports"`
	AllianceChats      []AllianceChatMessage `json:"allianceChats"`
	CombatEvents       []CombatEvent         `json:"-"`
}

var store = &Store{
	Users:           []UserRecord{},
	Alliances:       []Alliance{},
	AllianceInvites: []AllianceInvite{},
	Reinforcements:  []Reinforcement{},
	Messages:        []DirectMessage{},
	Reports:         []PlayerReport{},
	SpyMissions:     []SpyMission{},
	CapturedSpies:   []CapturedSpy{},
	SpyOrders:       []SpyOrder{},
	IntelRallies:    []IntelRally{},
	Marches:         []March{},
	Rallies:         []Rally{},
	Battles:            []ActiveBaseBattle{},
	Videos:             []VideoItem{},
	VideoNotifications: []VideoNotification{},
	VideoReports:       []VideoReport{},
	AllianceChats:      []AllianceChatMessage{},
	CombatEvents:       []CombatEvent{},
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	payload := append(salt, []byte(password)...)
	sum := sha256.Sum256(payload)
	return "sha256:" + hex.EncodeToString(salt) + ":" + hex.EncodeToString(sum[:]), nil
}

func verifyPassword(storedHash, password string) bool {
	parts := strings.Split(storedHash, ":")
	if len(parts) != 3 || parts[0] != "sha256" {
		return false
	}
	salt, err1 := hex.DecodeString(parts[1])
	expected, err2 := hex.DecodeString(parts[2])
	if err1 != nil || err2 != nil {
		return false
	}
	payload := append(salt, []byte(password)...)
	sum := sha256.Sum256(payload)
	return subtle.ConstantTimeCompare(sum[:], expected) == 1
}

func randomIntRange(minVal, maxVal int) (int, error) {
	span := int64(maxVal - minVal + 1)
	if span <= 0 {
		return minVal, nil
	}
	n, err := rand.Int(rand.Reader, big.NewInt(span))
	if err != nil {
		return 0, err
	}
	return minVal + int(n.Int64()), nil
}

func allocateUniqueCoordsLocked() (int, int, error) {
	for attempt := 0; attempt < 2000; attempt++ {
		bx, err := randomIntRange(worldMinCoord, worldMaxCoord)
		if err != nil {
			return 0, 0, err
		}
		by, err := randomIntRange(worldMinCoord, worldMaxCoord)
		if err != nil {
			return 0, 0, err
		}
		conflict := false
		for _, u := range store.Users {
			dx := float64(u.State.BaseX - bx)
			dy := float64(u.State.BaseY - by)
			if (u.State.BaseX == bx && u.State.BaseY == by) || math.Hypot(dx, dy) < minBaseSpacing {
				conflict = true
				break
			}
		}
		if !conflict {
			return bx, by, nil
		}
	}
	return 0, 0, errors.New("تعذر إيجاد إحداثيات شاغرة في المحيط")
}

func normalizeAllianceLocked(al *Alliance) bool {
	changed := false
	if al.MemberRoles == nil {
		al.MemberRoles = map[string]string{}
		changed = true
	}
	if al.LeaderID != "" && al.MemberRoles[al.LeaderID] != RoleLeader {
		al.MemberRoles[al.LeaderID] = RoleLeader
		changed = true
	}
	for _, mid := range al.MemberIDs {
		if al.MemberRoles[mid] == "" {
			if mid == al.LeaderID {
				al.MemberRoles[mid] = RoleLeader
			} else {
				al.MemberRoles[mid] = RoleMember
			}
			changed = true
		}
	}
	if al.Donations == nil {
		al.Donations = []AllianceDonation{}
		changed = true
	}
	if al.DonationTotals == nil {
		al.DonationTotals = map[string]int{}
		changed = true
	}
	if al.IntelAgents == nil {
		al.IntelAgents = map[string]IntelAgentRecord{}
		changed = true
	}
	if al.SalaryDebts == nil {
		al.SalaryDebts = map[string]int{}
		changed = true
	}
	if al.WarLogs == nil {
		al.WarLogs = []AllianceWarLog{}
		changed = true
	}
	return changed
}

func normalizeUserStateLocked(u *UserRecord) bool {
	changed := false
	if u.State.BaseX == 0 && u.State.BaseY == 0 {
		if bx, by, err := allocateUniqueCoordsLocked(); err == nil {
			u.State.BaseX = bx
			u.State.BaseY = by
			changed = true
		}
	}
	if u.State.BaseMaxHP <= 0 {
		u.State.BaseMaxHP = BaseDefaultMaxHP
		u.State.BaseHP = BaseDefaultMaxHP
		changed = true
	}
	if u.State.BaseSkin == "" {
		u.State.BaseSkin = "default"
		changed = true
	}
	if u.State.Ship.MaxHP <= 0 {
		u.State.Ship.MaxHP = ShipDefaultMaxHP
		u.State.Ship.HP = ShipDefaultMaxHP
		changed = true
	}
	if u.State.Ship.State == ShipStateReady && u.State.ShipCount <= 0 {
		u.State.ShipCount = 1
		changed = true
	}
	if u.State.SystemMail == nil {
		u.State.SystemMail = []SystemMailItem{}
		changed = true
	}
	for j := range u.State.SystemMail {
		if u.State.SystemMail[j].Category == "" {
			u.State.SystemMail[j].Category = "system"
			changed = true
		}
	}
	if u.State.XPMax <= 0 {
		u.State.XPMax = 100
		changed = true
	}
	if u.State.FollowingIDs == nil {
		u.State.FollowingIDs = []string{}
		changed = true
	}
	if u.State.FollowerIDs == nil {
		u.State.FollowerIDs = []string{}
		changed = true
	}
	return changed
}

func loadStore() error {
	store.mu.Lock()
	defer store.mu.Unlock()

	raw, err := os.ReadFile(dataFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			store.Users = []UserRecord{}
			return saveStoreLocked()
		}
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		store.Users = []UserRecord{}
		return nil
	}
	if err := json.Unmarshal(raw, store); err != nil {
		return err
	}

	updated := false
	for i := range store.Users {
		if normalizeUserStateLocked(&store.Users[i]) {
			updated = true
		}
	}
	if store.Alliances == nil {
		store.Alliances = []Alliance{}
	}
	for i := range store.Alliances {
		if normalizeAllianceLocked(&store.Alliances[i]) {
			updated = true
		}
	}
	if store.AllianceInvites == nil {
		store.AllianceInvites = []AllianceInvite{}
	}
	if store.Reinforcements == nil {
		store.Reinforcements = []Reinforcement{}
	}
	if store.Messages == nil {
		store.Messages = []DirectMessage{}
	}
	if store.Reports == nil {
		store.Reports = []PlayerReport{}
	}
	if store.SpyMissions == nil {
		store.SpyMissions = []SpyMission{}
	}
	if store.CapturedSpies == nil {
		store.CapturedSpies = []CapturedSpy{}
	}
	if store.SpyOrders == nil {
		store.SpyOrders = []SpyOrder{}
	}
	if store.IntelRallies == nil {
		store.IntelRallies = []IntelRally{}
	}
	if store.Marches == nil {
		store.Marches = []March{}
	}
	if store.Rallies == nil {
		store.Rallies = []Rally{}
	}
	if store.Battles == nil {
		store.Battles = []ActiveBaseBattle{}
	}
	if store.Videos == nil {
		store.Videos = []VideoItem{}
	}
	if store.VideoNotifications == nil {
		store.VideoNotifications = []VideoNotification{}
	}
	if store.VideoReports == nil {
		store.VideoReports = []VideoReport{}
	}
	if store.AllianceChats == nil {
		store.AllianceChats = []AllianceChatMessage{}
	}
	if updated {
		return saveStoreLocked()
	}
	return nil
}

func saveStoreLocked() error {
	raw, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	tmpFile := dataFile + ".tmp"
	if err := os.WriteFile(tmpFile, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmpFile, dataFile)
}

func generateID(prefix string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func withCORS(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
                w.Header().Set("Access-Control-Allow-Headers", "Content-Type, skip_zrok_interstitial")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func findAllianceLocked(alID string) *Alliance {
	if alID == "" {
		return nil
	}
	for i := range store.Alliances {
		if store.Alliances[i].ID == alID {
			return &store.Alliances[i]
		}
	}
	return nil
}

func getUserAllianceLocked(u *UserRecord) *Alliance {
	if u == nil || u.State.AllianceID == "" {
		return nil
	}
	return findAllianceLocked(u.State.AllianceID)
}

func getMemberRoleLocked(al *Alliance, userID string) string {
	if al == nil || userID == "" {
		return ""
	}
	if userID == al.LeaderID {
		return RoleLeader
	}
	if role, ok := al.MemberRoles[userID]; ok && role != "" {
		return role
	}
	return RoleMember
}

func getRoleLabel(role string) string {
	switch role {
	case RoleLeader:
		return "القائد"
	case RoleGeneral:
		return "الجنرال"
	case RoleDeputy:
		return "عضو نائب"
	case RoleCertified:
		return "عضو معتمد"
	case RoleAdvanced:
		return "عضو متقدم"
	default:
		return "عضو بسيط"
	}
}

func getRolePriority(role string) int {
	switch role {
	case RoleLeader:
		return 6
	case RoleGeneral:
		return 5
	case RoleDeputy:
		return 4
	case RoleCertified:
		return 3
	case RoleAdvanced:
		return 2
	default:
		return 1
	}
}

func isUserIntelLocked(u *UserRecord) (bool, *Alliance, IntelAgentRecord) {
	if u == nil || u.State.AllianceID == "" {
		return false, nil, IntelAgentRecord{}
	}
	al := findAllianceLocked(u.State.AllianceID)
	if al == nil || al.IntelAgents == nil {
		return false, al, IntelAgentRecord{}
	}
	rec, ok := al.IntelAgents[u.ID]
	return ok, al, rec
}

func isUserGeneralLocked(u *UserRecord) bool {
	if u == nil || u.State.AllianceID == "" {
		return false
	}
	al := findAllianceLocked(u.State.AllianceID)
	if al == nil {
		return false
	}
	return getMemberRoleLocked(al, u.ID) == RoleGeneral
}

func calcIntelSalaryPearls(u *UserRecord) int {
	if u == nil {
		return IntelSalaryBasePearls
	}
	pt := u.State.PersonalTechs
	techSum := pt.SecurityLevel + pt.IntelLevel + pt.MilitaryLevel + pt.EconomyLevel
	return IntelSalaryBasePearls + techSum*140 + u.State.Level*85
}

func calcGeneralSalaryPearls(u *UserRecord) int {
	if u == nil {
		return GeneralSalaryBasePearls
	}
	// راتب الجنرال يعتمد على تقنياته العسكرية الشخصية واجتهاده في قاعدته (وليس الاستخبارات)
	return GeneralSalaryBasePearls + u.State.PersonalTechs.MilitaryLevel*4500 + u.State.Level*500
}

func calcSpyMissionCost(att, tgt *UserRecord) (dist float64, fuelCost int, pearlCost int, commission int) {
	dist = math.Hypot(float64(tgt.State.BaseX-att.State.BaseX), float64(tgt.State.BaseY-att.State.BaseY))
	fuelCost = int(math.Max(45, math.Round(dist*0.45)))
	pearlCost = int(math.Max(120, math.Round(dist*1.15)))
	econBonus := float64(att.State.PersonalTechs.EconomyLevel+att.State.PersonalTechs.IntelLevel) * 0.04
	commission = int(math.Max(150, math.Round(float64(pearlCost)*(0.25+econBonus))))
	return dist, fuelCost, pearlCost, commission
}

func getAllianceTechsForUserLocked(u *UserRecord) AllianceTechLevels {
	al := getUserAllianceLocked(u)
	if al == nil {
		return AllianceTechLevels{}
	}
	return al.Techs
}

func getTechConfig(key string, nextLevel int) (name string, desc string, pearlCost int, durationMs int64, ok bool) {
	if nextLevel < 1 || nextLevel > MaxTechLevel {
		return "", "", 0, 0, false
	}
	switch key {
	case "rallySpeed":
		return "سرعة سير السفن في الحشود", "يزيد سرعة السفن في الحشود فقط (وليس الهجوم الشخصي) بنسبة +10% لكل مستوى", 600 * nextLevel, int64(20*nextLevel) * 1000, true
	case "buildSpeed":
		return "سرعة بناء السفن", "يقلل وقت بناء السفن لجميع أعضاء الحلف بنسبة 8% لكل مستوى", 700 * nextLevel, int64(25*nextLevel) * 1000, true
	case "battleCost":
		return "خفض تكاليف المعارك", "يخفض استهلاك اللؤلؤ والنفط عند شن الهجمات والحشود بنسبة 6% لكل مستوى", 800 * nextLevel, int64(25*nextLevel) * 1000, true
	case "buildCost":
		return "خفض تكاليف إنشاء السفن", "يخفض تكلفة اللؤلؤ اللازمة لتسريع وإنشاء السفن بنسبة 6% لكل مستوى", 750 * nextLevel, int64(25*nextLevel) * 1000, true
	case "soloSpeed":
		return "سرعة سير الحملة (الهجوم الشخصي)", "يزيد سرعة سير أسطولك أثناء الهجوم الشخصي بنسبة +10% لكل مستوى", 650 * nextLevel, int64(20*nextLevel) * 1000, true
	case "intelStealth":
		return "التمويه الاستخباراتي للحلف", "يخفض احتمالية كشف مخبري الحلف أثناء التجسس بنسبة 4% لكل مستوى", 900 * nextLevel, int64(25*nextLevel) * 1000, true
	default:
		return "", "", 0, 0, false
	}
}

func recalculateUnreadLocked(u *UserRecord) {
	unread := 0
	for _, m := range u.State.SystemMail {
		if m.Unread {
			unread++
		}
	}
	u.State.MailUnread = unread
}

func addMailToUserLocked(u *UserRecord, category, outcome, title, sender, bodyPlain, bodyHTML string) {
	addInteractiveMailToUserLocked(u, category, outcome, title, sender, bodyPlain, bodyHTML, MailActionButton{Enabled: false}, "", "", "")
}

func addInteractiveMailToUserLocked(u *UserRecord, category, outcome, title, sender, bodyPlain, bodyHTML string, actionBtn MailActionButton, mailKind, spyCaptureID, spyOrderID string) {
	mailID, _ := generateID("mail_")
	if category == "" {
		category = "system"
	}
	item := SystemMailItem{
		ID:           mailID,
		Category:     category,
		Outcome:      outcome,
		Title:        title,
		Sender:       sender,
		Time:         time.Now().UTC().Format("2006-01-02 15:04"),
		Coords:       fmt.Sprintf("X: %d | Y: %d", u.State.BaseX, u.State.BaseY),
		Unread:       true,
		Fav:          false,
		BodyHTML:     bodyHTML,
		BodyPlain:    bodyPlain,
		ActionBtn:    actionBtn,
		MailKind:     mailKind,
		SpyCaptureID: spyCaptureID,
		SpyOrderID:   spyOrderID,
	}
	if u.State.SystemMail == nil {
		u.State.SystemMail = []SystemMailItem{}
	}
	u.State.SystemMail = append([]SystemMailItem{item}, u.State.SystemMail...)
	recalculateUnreadLocked(u)
}

func handlePing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodGet {
		_, _ = w.Write([]byte("pong"))
	}
}

type authRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req authRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	username := strings.TrimSpace(req.Username)
	password := req.Password
	if username == "" || password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يرجى إدخال اسم المستخدم وكلمة المرور!"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	for _, u := range store.Users {
		if strings.EqualFold(u.Username, username) {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "اسم القائد مستخدم مسبقاً!"})
			return
		}
	}

	hash, err := hashPassword(password)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر تشفير كلمة المرور"})
		return
	}
	id, err := generateID("cmd_")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر توليد معرف الحساب"})
		return
	}
	baseX, baseY, err := allocateUniqueCoordsLocked()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر تخصيص موقع بحري للقاعدة"})
		return
	}

	now := time.Now().UTC().Format(time.RFC3339)
	rec := UserRecord{
		ID:           id,
		Username:     username,
		PasswordHash: hash,
		CreatedAt:    now,
		LastLogin:    now,
		State: PlayerState{
			Level: 1, XP: 0, XPMax: 100,
			Steel: 48500, Fuel: 5838, Gems: 640, Pearls: 40000,
			MailUnread: 0, QuestsDone: 3,
			BaseX: baseX, BaseY: baseY,
			BaseHP: BaseDefaultMaxHP, BaseMaxHP: BaseDefaultMaxHP, BaseSkin: "default",
			ShipCount: 0, BuildBatchCount: 0, ShipsBuilt: 0, ShipsLost: 0, WarsCount: 0,
			Ship: ShipState{
				HP:    ShipDefaultMaxHP,
				MaxHP: ShipDefaultMaxHP,
			},
			SystemMail: []SystemMailItem{},
		},
	}
	store.Users = append(store.Users, rec)
	if err := saveStoreLocked(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر حفظ بيانات الحساب"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true,
		"user": map[string]any{
			"id": rec.ID, "username": rec.Username, "createdAt": rec.CreatedAt, "state": rec.State,
		},
	})
}

func handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req authRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	username := strings.TrimSpace(req.Username)
	password := req.Password
	if username == "" || password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "أدخل اسم القائد وكلمة المرور أولاً!"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	for i := range store.Users {
		if strings.EqualFold(store.Users[i].Username, username) {
			if store.Users[i].State.Banned {
				msg := "هذا الحساب محظور من الإدارة!"
				if strings.TrimSpace(store.Users[i].State.BanReason) != "" {
					msg += " السبب: " + store.Users[i].State.BanReason
				}
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": msg, "banned": true})
				return
			}
			if !verifyPassword(store.Users[i].PasswordHash, password) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "كلمة المرور غير صحيحة!"})
				return
			}
			normalizeUserStateLocked(&store.Users[i])
			recalculateUnreadLocked(&store.Users[i])
			store.Users[i].LastLogin = time.Now().UTC().Format(time.RFC3339)
			if err := saveStoreLocked(); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر تحديث بيانات الدخول"})
				return
			}
			u := store.Users[i]
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"user": map[string]any{
					"id": u.ID, "username": u.Username, "createdAt": u.CreatedAt,
					"lastLogin": u.LastLogin, "state": u.State,
				},
			})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحساب غير موجود!"})
}

func handleUserProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	username := strings.TrimSpace(r.URL.Query().Get("username"))

	store.mu.RLock()
	defer store.mu.RUnlock()

	for _, u := range store.Users {
		if (id != "" && u.ID == id) || (username != "" && strings.EqualFold(u.Username, username)) {
			st := u.State
			if st.SystemMail == nil {
				st.SystemMail = []SystemMailItem{}
			}
			role := ""
			roleLabel := ""
			var techs AllianceTechLevels
			if al := findAllianceLocked(u.State.AllianceID); al != nil {
				role = getMemberRoleLocked(al, u.ID)
				roleLabel = getRoleLabel(role)
				techs = al.Techs
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true,
				"user": map[string]any{
					"id": u.ID, "username": u.Username, "createdAt": u.CreatedAt,
					"lastLogin": u.LastLogin, "state": st,
					"allianceRole": role, "allianceRoleLabel": roleLabel,
					"allianceTechs": techs,
				},
			})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
}

func handleBaseSkin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ID   string `json:"id"`
		Skin string `json:"skin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	u := findUserLocked(strings.TrimSpace(req.ID), "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	skin := strings.TrimSpace(req.Skin)
	if skin == "" {
		skin = "default"
	}
	u.State.BaseSkin = skin
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "baseSkin": u.State.BaseSkin})
}

func handleAllBases(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	bases := make([]PublicBase, 0, len(store.Users))
	for _, u := range store.Users {
		if u.State.Banned {
			continue
		}
		hp := u.State.BaseHP
		maxHP := u.State.BaseMaxHP
		if maxHP <= 0 {
			maxHP = BaseDefaultMaxHP
			hp = BaseDefaultMaxHP
		}
		bases = append(bases, PublicBase{
			ID: u.ID, Username: u.Username, Level: u.State.Level,
			BaseX: u.State.BaseX, BaseY: u.State.BaseY,
			BaseHP: hp, BaseMaxHP: maxHP, BaseSkin: u.State.BaseSkin, BurningUntil: u.State.BurningUntil,
			AllianceID: u.State.AllianceID, AllianceTag: u.State.AllianceTag,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "bases": bases})
}

func findUserLocked(id, username string) *UserRecord {
	for i := range store.Users {
		if (id != "" && store.Users[i].ID == id) ||
			(username != "" && strings.EqualFold(store.Users[i].Username, username)) {
			return &store.Users[i]
		}
	}
	return nil
}

func completeBuildLocked(u *UserRecord) {
	count := u.State.BuildBatchCount
	if count <= 0 {
		count = 1
	}
	u.State.Ship.State = ShipStateReady
	u.State.Ship.BuildEnd = 0
	u.State.Ship.X = float64(u.State.BaseX) + ShipSpawnOffset
	u.State.Ship.Y = float64(u.State.BaseY)
	u.State.Ship.Heading = 0
	u.State.Ship.Speed = 0
	u.State.Ship.TargetX = 0
	u.State.Ship.TargetY = 0
	u.State.Ship.MaxHP = ShipDefaultMaxHP
	u.State.Ship.HP = ShipDefaultMaxHP

	u.State.ShipCount += count
	u.State.ShipsBuilt += count
	u.State.BuildBatchCount = 0
}

func addXPLocked(u *UserRecord, xp int) {
	u.State.XP += xp
	for u.State.XP >= u.State.XPMax && u.State.XPMax > 0 {
		u.State.XP -= u.State.XPMax
		u.State.Level++
		u.State.XPMax = int(float64(u.State.XPMax) * 1.35)
	}
}

func processAllianceUpgradesLocked(nowMs int64) {
	changed := false
	for i := range store.Alliances {
		al := &store.Alliances[i]
		if al.ActiveUpgrade == nil || nowMs < al.ActiveUpgrade.EndAt {
			continue
		}
		key := al.ActiveUpgrade.TechKey
		lvl := al.ActiveUpgrade.TargetLevel
		if lvl > MaxTechLevel {
			lvl = MaxTechLevel
		}
		switch key {
		case "rallySpeed":
			al.Techs.RallySpeed = lvl
		case "buildSpeed":
			al.Techs.BuildSpeed = lvl
		case "battleCost":
			al.Techs.BattleCost = lvl
		case "buildCost":
			al.Techs.BuildCost = lvl
		case "soloSpeed":
			al.Techs.SoloSpeed = lvl
		case "intelStealth":
			al.Techs.IntelStealth = lvl
		}
		al.ActiveUpgrade = nil
		changed = true
	}
	if changed {
		_ = saveStoreLocked()
	}
}

func buildSpyReportContentLocked(attacker, target *UserRecord, accurate98 bool, includeTreasury bool, nowMs int64) (plain string, html string) {
	var r1, r2, r3 int
	if accurate98 {
		r1, _ = randomIntRange(98, 102)
		r2, _ = randomIntRange(98, 102)
		r3, _ = randomIntRange(98, 102)
	} else {
		r1, _ = randomIntRange(85, 115)
		r2, _ = randomIntRange(82, 118)
		r3, _ = randomIntRange(85, 115)
	}

	approxShips := int(math.Round(float64(target.State.ShipCount) * float64(r1) / 100.0))
	if target.State.ShipCount > 0 && approxShips == 0 {
		approxShips = 1
	}
	approxPearls := int(math.Round(float64(target.State.Pearls) * float64(r2) / 100.0))
	approxFuel := int(math.Round(target.State.Fuel * float64(r3) / 100.0))

	pearlsText := fmt.Sprintf("~%d لؤلؤة", approxPearls)
	if accurate98 {
		pearlsText = fmt.Sprintf("%d لؤلؤة (دقة 98%%)", approxPearls)
	}
	if target.State.PersonalTechs.SecurityLevel >= 8 && attacker.State.PersonalTechs.IntelLevel < MaxPersonalTechLevel {
		pearlsText = "🔒 محمي بتقنية أمنية عالية (المستوى 8+) — يستحيل كشفه إلا بتقنية استخبارات MAX"
	}

	isBuildingStr := "لا يصنع سفناً حالياً"
	if target.State.Ship.State == ShipStateBuilding {
		isBuildingStr = fmt.Sprintf("نعم، جالس يصنع الآن (حوالي %d سفن)", target.State.BuildBatchCount)
	}

	spyingOnStr := "لا يتجسس على أي لاعب حالياً"
	for _, other := range store.SpyMissions {
		if other.AttackerID == target.ID && !other.Completed && nowMs < other.CompleteAt {
			spyingOnStr = fmt.Sprintf("نعم، يتجسس سراً على القائد (%s)", other.TargetName)
			break
		}
	}

	treasuryLine := ""
	treasuryHTML := ""
	if includeTreasury {
		if al := getUserAllianceLocked(target); al != nil {
			treasuryLine = fmt.Sprintf("\n• خزينة حلف الخصم (%s): %d لؤلؤة بحرية (كشف سري مشترك!)", al.Name, al.TreasuryPearls)
			treasuryHTML = fmt.Sprintf("<li>خزينة حلف الخصم (%s): <b style='color:#fbbf24'>%d لؤلؤة</b> (كشف سري مشترك!)</li>", al.Name, al.TreasuryPearls)
		} else {
			treasuryLine = "\n• خزينة الحلف: الهدف غير منضم لحلف"
			treasuryHTML = "<li>خزينة الحلف: <b>الهدف غير منضم لحلف</b></li>"
		}
	}

	targetLabel := target.Username
	if target.State.AllianceTag != "" {
		targetLabel = fmt.Sprintf("(%s) %s", target.State.AllianceTag, target.Username)
	}
	precisionLabel := "تقريبي"
	if accurate98 {
		precisionLabel = "دقيق بنسبة 98% (حشد استخباراتي سري)"
	}

	plain = fmt.Sprintf(
		"تقرير استخباراتي (%s) للقاعدة %s:\n"+
			"• الأسطول: %d سفينة\n"+
			"• اللؤلؤ البحري: %s\n"+
			"• النفط: ~%d برميل\n"+
			"• حالة بناء السفن: %s\n"+
			"• نشاط التجسس: %s\n"+
			"• صحة القاعدة: ~%d / %d%s",
		precisionLabel, targetLabel, approxShips, pearlsText, approxFuel, isBuildingStr, spyingOnStr,
		int(target.State.BaseHP), int(target.State.BaseMaxHP), treasuryLine,
	)

	html = fmt.Sprintf(
		"<p><strong>تقرير تجسس (%s) على %s</strong></p>"+
			"<ul>"+
			"<li>الأسطول: <b>%d سفينة</b></li>"+
			"<li>اللؤلؤ البحري: <b>%s</b></li>"+
			"<li>النفط: <b>~%d برميل</b></li>"+
			"<li>تصنيع السفن الآن: <b>%s</b></li>"+
			"<li>نشاط التجسس: <b>%s</b></li>"+
			"<li>صحة القاعدة: <b>~%d / %d</b></li>%s"+
			"</ul>",
		precisionLabel, targetLabel, approxShips, pearlsText, approxFuel, isBuildingStr, spyingOnStr,
		int(target.State.BaseHP), int(target.State.BaseMaxHP), treasuryHTML,
	)
	return plain, html
}

func triggerSpyDetectionLocked(attacker, target *UserRecord, nowMs int64) {
	alName := "بدون حلف"
	if attacker.State.AllianceName != "" {
		alName = attacker.State.AllianceName
	}

	scenarios := []string{
		fmt.Sprintf("حسب استخباراتنا رصدنا جاسوس القائد (%s) من الحلف (%s) يعد سفننا الحربية في الميناء، وأمسكنا به! يمكنك طلب فدية أو إطلاق سراحه (سيتم إطلاق سراحه تلقائياً بعد 5 أيام).", attacker.Username, alName),
		fmt.Sprintf("حسب استخباراتنا رصدنا جاسوس القائد (%s) من الحلف (%s) وهو يعد براميل النفط الخاصة بنا في المستودعات، وأمسكنا به! يمكنك طلب فدية أو إطلاق سراحه (سيتم إطلاق سراحه تلقائياً بعد 5 أيام).", attacker.Username, alName),
		fmt.Sprintf("حسب استخباراتنا رصدنا جاسوس القائد (%s) من الحلف (%s) وهو يعد اللؤلؤ في خزينة القاعدة مستغلاً ثغرة أمنية من أحد الحراس المتهاونين، وأمسكنا به! طور ميزة الأمن للمستوى 8 لكي تجعل اللؤلؤ مستحيل التجسس عليه سوى من هو مطور ميزة الاستخبارات MAX.", attacker.Username, alName),
		fmt.Sprintf("حسب استخباراتنا رصدنا جاسوس القائد (%s) من الحلف (%s) وهو يتسلل قرب غرفة القيادة محاولاً فك شيفرة اتصالاتنا وتحركات الأساطيل، وأمسكنا به! يمكنك طلب فدية أو إطلاق سراحه (سيتم إطلاق سراحه تلقائياً بعد 5 أيام).", attacker.Username, alName),
	}
	pickIdx, _ := randomIntRange(0, len(scenarios)-1)
	if pickIdx < 0 || pickIdx >= len(scenarios) {
		pickIdx = 0
	}
	msgText := scenarios[pickIdx]

	capID, _ := generateID("cap_")
	store.CapturedSpies = append(store.CapturedSpies, CapturedSpy{
		ID:                   capID,
		AttackerID:           attacker.ID,
		AttackerName:         attacker.Username,
		AttackerAllianceID:   attacker.State.AllianceID,
		AttackerAllianceName: alName,
		TargetID:             target.ID,
		TargetName:           target.Username,
		CapturedAt:           nowMs,
		ReleaseAt:            nowMs + SpyCaptureDurationMs,
		Released:             false,
		Scenario:             msgText,
	})

	secHint := "اضغط هنا لتطوير تقنية الفردية الخاصة بجهاز الاستخبارات في المجال الأمني (المستوى 8 يحمي اللؤلؤ تماماً)."
	targetHTML := fmt.Sprintf(
		"<p style='color:#fca5a5;font-weight:bold'>🚨 %s</p><p style='color:#7dd3fc;margin-top:8px'>🛡️ %s</p>",
		msgText, secHint,
	)
	btn := MailActionButton{
		Enabled: true,
		Label:   "🛡️ تطوير تقنية الأمن (المستوى 8)",
		URL:     "game.html?openTech=security",
		Color:   "blue",
	}
	addInteractiveMailToUserLocked(target, "system", "win", "🚨 القبض على جاسوس: "+attacker.Username, "جهاز أمن القاعدة", msgText+"\n\n"+secHint, targetHTML, btn, "spy_captured", capID, "")

	attPlain := fmt.Sprintf("⚠️ تم كشف جاسوسك وأسره لدى القائد (%s)!\nلن يتمكن من تنفيذ أي مهام تجسس لمدة 5 أيام ما لم تدفع الفدية أو تشن حرباً ناجحة على قاعدته لتحريره.", target.Username)
	attHTML := fmt.Sprintf("<p style='color:#fca5a5'>⚠️ %s</p>", attPlain)
	addMailToUserLocked(attacker, "system", "lose", "🚨 انكشاف وأسر جاسوسك!", "جهاز الاستخبارات", attPlain, attHTML)
}

func processSpyMissionsLocked(nowMs int64) {
	changed := false
	for i := range store.SpyMissions {
		m := &store.SpyMissions[i]
		if m.Completed || nowMs < m.CompleteAt {
			continue
		}
		m.Completed = true
		changed = true

		attacker := findUserLocked(m.AttackerID, "")
		target := findUserLocked(m.TargetID, "")
		if attacker == nil || target == nil {
			continue
		}

		// حساب احتمالية الكشف
		detectChance := 28.0
		if m.IsIntelAgent {
			detectChance -= 16.0
			if al := getUserAllianceLocked(attacker); al != nil {
				detectChance -= float64(al.Techs.IntelStealth) * 4.0
			}
		}
		detectChance -= float64(attacker.State.PersonalTechs.IntelLevel) * 1.5
		detectChance += float64(target.State.PersonalTechs.SecurityLevel) * 2.5
		if detectChance < 5.0 {
			detectChance = 5.0
		}
		if detectChance > 78.0 {
			detectChance = 78.0
		}

		roll, _ := randomIntRange(1, 100)
		if float64(roll) <= detectChance {
			triggerSpyDetectionLocked(attacker, target, nowMs)
			continue
		}

		plain, html := buildSpyReportContentLocked(attacker, target, false, false, nowMs)
		addMailToUserLocked(attacker, "system", "", "تقرير تجسس: "+target.Username, "جهاز الاستخبارات", plain, html)
		if m.ReportToID != "" && m.ReportToID != attacker.ID {
			if leader := findUserLocked(m.ReportToID, ""); leader != nil {
				addMailToUserLocked(leader, "system", "", "🕵️ تقرير سري من المخبر ("+attacker.Username+") عن "+target.Username, "الجهاز الاستخباراتي المعتمد", plain, html)
			}
		}
	}
	if changed {
		_ = saveStoreLocked()
	}
}

func processIntelRalliesLocked(nowMs int64) {
	changed := false
	for i := range store.IntelRallies {
		ir := &store.IntelRallies[i]
		if ir.Completed || nowMs < ir.CompleteAt {
			continue
		}
		ir.Completed = true
		changed = true

		al := findAllianceLocked(ir.AllianceID)
		initiator := findUserLocked(ir.InitiatorID, "")
		target := findUserLocked(ir.TargetID, "")
		if initiator == nil || target == nil {
			continue
		}

		// نسبة كشف منخفضة بفضل القافلة المشتركة لكنها غير منعدمة
		detectChance := 14.0 - float64(len(ir.ParticipantIDs))*1.5
		if al != nil {
			detectChance -= float64(al.Techs.IntelStealth) * 2.0
		}
		if detectChance < 4.0 {
			detectChance = 4.0
		}
		roll, _ := randomIntRange(1, 100)
		if float64(roll) <= detectChance {
			triggerSpyDetectionLocked(initiator, target, nowMs)
			continue
		}

		plain, html := buildSpyReportContentLocked(initiator, target, true, true, nowMs)
		title := "🕵️‍♂️ تقرير الحشد الاستخباراتي السري (98%): " + target.Username
		if al != nil {
			if leader := findUserLocked(al.LeaderID, ""); leader != nil {
				addMailToUserLocked(leader, "system", "win", title, "رئيس الاستخبارات السرية", plain, html)
			}
		}
		for _, pid := range ir.ParticipantIDs {
			if al != nil && pid == al.LeaderID {
				continue
			}
			if pUser := findUserLocked(pid, ""); pUser != nil {
				addMailToUserLocked(pUser, "system", "win", title, "رئيس الاستخبارات السرية", plain, html)
			}
		}
	}
	if changed {
		_ = saveStoreLocked()
	}
}

func processCapturedSpiesLocked(nowMs int64) {
	changed := false
	for i := range store.CapturedSpies {
		c := &store.CapturedSpies[i]
		if c.Released || nowMs < c.ReleaseAt {
			continue
		}
		c.Released = true
		changed = true
		if att := findUserLocked(c.AttackerID, ""); att != nil {
			msg := fmt.Sprintf("تم إطلاق سراح جاسوسك تلقائياً بعد مرور 5 أيام من أسره لدى القائد (%s). يمكنك الآن استئناف مهام التجسس.", c.TargetName)
			addMailToUserLocked(att, "system", "win", "🔓 إطلاق سراح الجاسوس تلقائياً", "جهاز الاستخبارات", msg, "<p>"+msg+"</p>")
		}
	}
	if changed {
		_ = saveStoreLocked()
	}
}

func processSalariesLocked(nowMs int64) {
	changed := false
	for ai := range store.Alliances {
		al := &store.Alliances[ai]
		if al.SalaryDebts == nil {
			al.SalaryDebts = map[string]int{}
		}
		if al.SalariesFrozen {
			continue
		}
		leader := findUserLocked(al.LeaderID, "")

		treasuryUsedTotal := 0
		treasuryInformants := make([]string, 0)
		treasuryGenerals := make([]string, 0)

		// 1. رواتب المخبرين كل 12 ساعة
		for uid, rec := range al.IntelAgents {
			if rec.LastSalaryAt == 0 {
				rec.LastSalaryAt = nowMs
				al.IntelAgents[uid] = rec
				changed = true
				continue
			}
			if nowMs-rec.LastSalaryAt < IntelSalaryIntervalMs {
				continue
			}
			agent := findUserLocked(uid, "")
			if agent == nil {
				continue
			}
			salary := calcIntelSalaryPearls(agent)
			rec.LastSalaryAt = nowMs
			al.IntelAgents[uid] = rec
			changed = true

			if leader != nil && leader.State.Pearls >= salary {
				leader.State.Pearls -= salary
				agent.State.Pearls += salary
				aMsg := fmt.Sprintf("تم صرف راتبك الاستخباراتي الدوري (كل 12 ساعة): +%d لؤلؤة بحرية تم سحبها من قائد الحلف (%s).", salary, leader.Username)
				lMsg := fmt.Sprintf("تم خصم %d لؤلؤة بحرية تلقائياً من رصيدك كراتب كل 12 ساعة للمخبر (%s).", salary, agent.Username)
				addMailToUserLocked(agent, "resources", "win", "💰 راتب الجهاز الاستخباراتي (12 ساعة)", "خزينة القيادة", aMsg, "<p>"+aMsg+"</p>")
				addMailToUserLocked(leader, "resources", "", "💸 خصم راتب المخبر السري", "نظام الحلف التلقائي", lMsg, "<p>"+lMsg+"</p>")
			} else if al.TreasuryPearls >= salary {
				al.TreasuryPearls -= salary
				agent.State.Pearls += salary
				treasuryUsedTotal += salary
				treasuryInformants = append(treasuryInformants, fmt.Sprintf("%s (%d لؤلؤة)", agent.Username, salary))
				aMsg := fmt.Sprintf("تم صرف راتبك الاستخباراتي الدوري (كل 12 ساعة): +%d لؤلؤة بحرية تم سحبها من خزينة الحلف.", salary)
				addMailToUserLocked(agent, "resources", "win", "💰 راتب الجهاز الاستخباراتي (خزينة الحلف)", "خزينة الحلف", aMsg, "<p>"+aMsg+"</p>")
			} else {
				al.SalaryDebts[agent.ID] += salary
				aMsg := fmt.Sprintf("⚠️ لم يتم دفع راتبك الاستخباراتي الحالي (%d لؤلؤة) بسبب نفاد اللؤلؤ من خزينة الحلف وحساب القائد. سيتم تعويضك فور توفر اللؤلؤ في الخزينة أو حساب القائد. إجمالي مستحقاتك غير المدفوعة: %d لؤلؤة.", salary, al.SalaryDebts[agent.ID])
				addMailToUserLocked(agent, "resources", "lose", "⚠️ تعذر صرف الراتب الاستخباراتي", "نظام رواتب الحلف", aMsg, "<p>"+aMsg+"</p>")
			}
		}

		// 2. رواتب الجنرالات كل 3 أيام (من حساب القائد أولاً ثم خزينة الحلف)
		for _, mid := range al.MemberIDs {
			if getMemberRoleLocked(al, mid) != RoleGeneral {
				continue
			}
			u := findUserLocked(mid, "")
			if u == nil {
				continue
			}
			if u.State.LastGeneralPay == 0 {
				u.State.LastGeneralPay = nowMs
				changed = true
				continue
			}
			if nowMs-u.State.LastGeneralPay < GeneralSalaryIntervalMs {
				continue
			}
			salary := calcGeneralSalaryPearls(u)
			u.State.LastGeneralPay = nowMs
			changed = true

			if leader != nil && leader.State.Pearls >= salary {
				leader.State.Pearls -= salary
				u.State.Pearls += salary
				gMsg := fmt.Sprintf("🎖️ تم صرف راتب رتبة الجنرال الدوري (كل 3 أيام): +%d لؤلؤة بحرية (تم السحب من حساب القائد %s).", salary, leader.Username)
				lMsg := fmt.Sprintf("تم خصم %d لؤلؤة بحرية من رصيدك لصرف راتب الجنرال (%s).", salary, u.Username)
				addMailToUserLocked(u, "resources", "win", "🎖️ راتب الجنرال العسكري", "القيادة العليا للحلف", gMsg, "<p>"+gMsg+"</p>")
				addMailToUserLocked(leader, "resources", "", "💸 خصم راتب الجنرال", "نظام الحلف التلقائي", lMsg, "<p>"+lMsg+"</p>")
			} else if al.TreasuryPearls >= salary {
				al.TreasuryPearls -= salary
				u.State.Pearls += salary
				treasuryUsedTotal += salary
				treasuryGenerals = append(treasuryGenerals, fmt.Sprintf("%s (%d لؤلؤة)", u.Username, salary))
				gMsg := fmt.Sprintf("🎖️ تم صرف راتب رتبة الجنرال الدوري (كل 3 أيام): +%d لؤلؤة بحرية (تم السحب من خزينة الحلف).", salary)
				addMailToUserLocked(u, "resources", "win", "🎖️ راتب الجنرال العسكري (خزينة الحلف)", "خزينة الحلف", gMsg, "<p>"+gMsg+"</p>")
			} else {
				al.SalaryDebts[u.ID] += salary
				gMsg := fmt.Sprintf("⚠️ لم يتم دفع راتب الجنرال الحالي (%d لؤلؤة) بسبب نفاد اللؤلؤ من خزينة الحلف وحساب القائد. سيتم تعويضك في حال توفر اللؤلؤ في الخزينة أو حساب القائد. إجمالي مستحقاتك غير المدفوعة: %d لؤلؤة.", salary, al.SalaryDebts[u.ID])
				addMailToUserLocked(u, "resources", "lose", "⚠️ تعذر صرف راتب الجنرال", "نظام رواتب الحلف", gMsg, "<p>"+gMsg+"</p>")
			}
		}

		// إشعار القائد إذا تم السحب من خزينة الحلف بسبب نفاد رصيده
		if treasuryUsedTotal > 0 && leader != nil {
			parts := make([]string, 0)
			if len(treasuryInformants) > 0 {
				parts = append(parts, "المخبرين: "+strings.Join(treasuryInformants, "، "))
			}
			if len(treasuryGenerals) > 0 {
				parts = append(parts, "الجنرال: "+strings.Join(treasuryGenerals, "، "))
			}
			lMsg := fmt.Sprintf("لقد نفذ اللؤلؤ من عندك وتم الخصم من خزينة الحلف ودفع رواتب [%s] بإجمالي خصم من الخزينة قدره %d لؤلؤة بحرية.", strings.Join(parts, " | "), treasuryUsedTotal)
			addMailToUserLocked(leader, "resources", "", "🏦 خصم رواتب من خزينة الحلف", "خزينة الحلف", lMsg, "<p>"+lMsg+"</p>")
		}
	}

	if changed {
		_ = saveStoreLocked()
	}
}

func processRalliesLocked(nowMs int64) {
	changed := false
	for i := range store.Rallies {
		r := &store.Rallies[i]
		if r.Launched || nowMs < r.LaunchAt {
			continue
		}
		r.Launched = true
		changed = true

		totalShips := 0
		contributors := make([]MarchContribution, 0)
		for j := range r.Participants {
			p := &r.Participants[j]
			if p.Status == "arrived" || (p.ArriveAt > 0 && nowMs >= p.ArriveAt) {
				p.Status = "arrived"
				if p.ShipCount > 0 {
					totalShips += p.ShipCount
					contributors = append(contributors, MarchContribution{
						UserID:      p.UserID,
						Username:    p.Username,
						AllianceTag: p.AllianceTag,
						ShipCount:   p.ShipCount,
						FromX:       p.FromX,
						FromY:       p.FromY,
					})
				}
			}
		}

		if totalShips <= 0 {
			continue
		}

		// تقنية الحلف: سرعة سير السفن في حالة الحشود فقط + امتياز الجنرال وتضحية المخبر
		speedMult := 1.0
		if al := findAllianceLocked(r.AllianceID); al != nil && al.Techs.RallySpeed > 0 {
			speedMult += 0.10 * float64(al.Techs.RallySpeed)
		}
		if leaderUser := findUserLocked(r.LeaderID, ""); leaderUser != nil {
			if isUserGeneralLocked(leaderUser) {
				speedMult += 0.06
			}
			if isIntel, _, _ := isUserIntelLocked(leaderUser); isIntel {
				speedMult *= 0.80
			}
		}

		dist := math.Hypot(float64(r.TargetX-r.BaseX), float64(r.TargetY-r.BaseY))
		travelMs := int64(math.Max(4000, (dist/(MarchSpeedUnitsPerSec*speedMult))*1000.0))

		marchID, _ := generateID("mrc_")
		store.Marches = append(store.Marches, March{
			ID:             marchID,
			Kind:           "rally_attack",
			OwnerID:        r.LeaderID,
			OwnerName:      r.LeaderName,
			AllianceID:     r.AllianceID,
			AllianceTag:    r.LeaderTag,
			RallyID:        r.ID,
			FromX:          float64(r.BaseX),
			FromY:          float64(r.BaseY),
			ToX:            float64(r.TargetX),
			ToY:            float64(r.TargetY),
			TargetUserID:   r.TargetID,
			TargetUsername: r.TargetName,
			ShipCount:      totalShips,
			Contributors:   contributors,
			StartTime:      nowMs,
			ArriveTime:     nowMs + travelMs,
			Status:         "moving",
		})
	}
	if changed {
		_ = saveStoreLocked()
	}
}

func processMarchesLocked(nowMs int64) {
	changed := false
	for i := range store.Marches {
		m := &store.Marches[i]
		if m.Status != "moving" || nowMs < m.ArriveTime {
			continue
		}
		changed = true

		switch m.Kind {
		case "rally_join":
			m.Status = "done"
			for ri := range store.Rallies {
				if store.Rallies[ri].ID == m.RallyID {
					for pi := range store.Rallies[ri].Participants {
						if store.Rallies[ri].Participants[pi].UserID == m.OwnerID &&
							store.Rallies[ri].Participants[pi].Status == "en_route" {
							store.Rallies[ri].Participants[pi].Status = "arrived"
						}
					}
				}
			}

		case "reinforce":
			m.Status = "done"
			rfID, _ := generateID("rf_")
			store.Reinforcements = append(store.Reinforcements, Reinforcement{
				ID:          rfID,
				OwnerID:     m.OwnerID,
				OwnerName:   m.OwnerName,
				AllianceTag: m.AllianceTag,
				TargetID:    m.TargetUserID,
				ShipCount:   m.ShipCount,
				ArrivedAt:   nowMs,
			})
			if tgt := findUserLocked(m.TargetUserID, ""); tgt != nil {
				addMailToUserLocked(
					tgt, "system", "",
					fmt.Sprintf("وصول دعم عسكري من %s", m.OwnerName),
					"قيادة الحلف",
					fmt.Sprintf("وصلت %d سفينة دعم من زميلك في الحلف (%s) لحماية قاعدتك.", m.ShipCount, m.OwnerName),
					fmt.Sprintf("<p>وصلت <b>%d سفينة</b> دعم من زميلك <b>%s</b> للدفاع عن قاعدتك.</p>", m.ShipCount, m.OwnerName),
				)
			}

		case "return":
			m.Status = "done"
			owner := findUserLocked(m.OwnerID, "")
			if owner != nil {
				owner.State.ShipCount += m.ShipCount
				if owner.State.ShipCount > 0 && owner.State.Ship.State == ShipStateNone {
					owner.State.Ship.State = ShipStateReady
					owner.State.Ship.X = float64(owner.State.BaseX) + ShipSpawnOffset
					owner.State.Ship.Y = float64(owner.State.BaseY)
					owner.State.Ship.HP = ShipDefaultMaxHP
					owner.State.Ship.MaxHP = ShipDefaultMaxHP
				}
			}

		case "solo_attack", "rally_attack":
			m.Status = "done"
			target := findUserLocked(m.TargetUserID, "")
			if target == nil {
				continue
			}
			battleID, _ := generateID("btl_")
			if target.State.BaseMaxHP <= 0 {
				target.State.BaseMaxHP = BaseDefaultMaxHP
			}
			if target.State.BaseHP <= 0 {
				target.State.BaseHP = target.State.BaseMaxHP
			}

			// جمع سفن الدعم المتواجدة في قاعدة المدافع
			reinforceShips := 0
			for _, rf := range store.Reinforcements {
				if rf.TargetID == target.ID && rf.ShipCount > 0 {
					reinforceShips += rf.ShipCount
				}
			}

			totalFleet := float64(m.ShipCount + target.State.ShipCount + reinforceShips)
			battleDurMs := int64(12000 + math.Min(23000, totalFleet*45.0+(target.State.BaseHP/BaseDefaultMaxHP)*4000.0))
			store.Battles = append(store.Battles, ActiveBaseBattle{
				ID:             battleID,
				AttackerID:     m.OwnerID,
				AttackerName:   m.OwnerName,
				AttackerX:      int(math.Round(m.FromX)),
				AttackerY:      int(math.Round(m.FromY)),
				TargetID:       target.ID,
				TargetName:     target.Username,
				IsRally:        m.Kind == "rally_attack",
				AllianceID:     m.AllianceID,
				AllianceTag:    m.AllianceTag,
				Contributors:   m.Contributors,
				AttackerShips:  m.ShipCount,
				StartTime:      nowMs,
				EndTime:        nowMs + battleDurMs,
				LastTickTime:   nowMs,
				InitialDefShip: target.State.ShipCount + reinforceShips,
				InitialAttShip: m.ShipCount,
			})
		}
	}
	if changed {
		_ = saveStoreLocked()
	}
}

func appendWarLogToAllianceLocked(alID string, logEntry AllianceWarLog) {
	if alID == "" {
		return
	}
	al := findAllianceLocked(alID)
	if al == nil {
		return
	}
	al.WarLogs = append([]AllianceWarLog{logEntry}, al.WarLogs...)
	if len(al.WarLogs) > 80 {
		al.WarLogs = al.WarLogs[:80]
	}
}

func processBattlesLocked(nowMs int64) {
	if len(store.Battles) == 0 {
		return
	}
	changed := false
	remaining := make([]ActiveBaseBattle, 0, len(store.Battles))

	for i := range store.Battles {
		b := &store.Battles[i]
		target := findUserLocked(b.TargetID, "")
		if target == nil {
			continue
		}

		// حساب مجموع سفن الدعم عند المدافع
		reinforceTotal := 0
		for _, rf := range store.Reinforcements {
			if rf.TargetID == target.ID && rf.ShipCount > 0 {
				reinforceTotal += rf.ShipCount
			}
		}
		totalDefShips := target.State.ShipCount + reinforceTotal

		if nowMs-b.LastTickTime >= 800 {
			b.LastTickTime = nowMs
			changed = true

			if totalDefShips > 0 && b.AttackerShips > 0 {
				defLoss := int(math.Max(1, math.Round(float64(b.AttackerShips)*0.09)))
				attLoss := int(math.Max(0, math.Round(float64(totalDefShips)*0.075)))
				if defLoss > totalDefShips {
					defLoss = totalDefShips
				}
				if attLoss > b.AttackerShips {
					attLoss = b.AttackerShips
				}

				// خصم الخسائر أولاً من سفن المدافع ثم من سفن الدعم إن لزم
				if defLoss <= target.State.ShipCount {
					target.State.ShipCount -= defLoss
					target.State.ShipsLost += defLoss
				} else {
					remLoss := defLoss - target.State.ShipCount
					target.State.ShipsLost += target.State.ShipCount
					target.State.ShipCount = 0
					for ri := range store.Reinforcements {
						if store.Reinforcements[ri].TargetID == target.ID && store.Reinforcements[ri].ShipCount > 0 && remLoss > 0 {
							take := remLoss
							if take > store.Reinforcements[ri].ShipCount {
								take = store.Reinforcements[ri].ShipCount
							}
							store.Reinforcements[ri].ShipCount -= take
							remLoss -= take
						}
					}
				}
				b.AttackerShips -= attLoss
			}

			reinforceAfterTick := 0
			for _, rf := range store.Reinforcements {
				if rf.TargetID == target.ID && rf.ShipCount > 0 {
					reinforceAfterTick += rf.ShipCount
				}
			}
			totalDefAfterTick := target.State.ShipCount + reinforceAfterTick

			if b.AttackerShips > 0 && totalDefAfterTick == 0 {
				dmg := float64(b.AttackerShips) * 18.0
				if dmg < 55 {
					dmg = 55
				}
				target.State.BaseHP = math.Max(0, target.State.BaseHP-dmg)

				evID, _ := generateID("ev_")
				store.CombatEvents = append(store.CombatEvents, CombatEvent{
					ID:         evID,
					Type:       "base_hit",
					AttackerID: b.ID,
					TargetID:   target.ID,
					TargetName: target.Username,
					HP:         target.State.BaseHP,
					Timestamp:  nowMs,
				})
			}
		}

		// إعادة حساب سفن الدفاع المتبقية
		reinforceTotalAfter := 0
		for _, rf := range store.Reinforcements {
			if rf.TargetID == target.ID && rf.ShipCount > 0 {
				reinforceTotalAfter += rf.ShipCount
			}
		}
		totalDefAfter := target.State.ShipCount + reinforceTotalAfter

		battleFinished := target.State.BaseHP <= 0 || b.AttackerShips <= 0 || nowMs >= b.EndTime
		if !battleFinished {
			remaining = append(remaining, *b)
			continue
		}

		changed = true
		attackersWon := target.State.BaseHP <= 0 || (b.AttackerShips > 0 && totalDefAfter == 0)
		if attackersWon {
			target.State.BaseHP = 0
			target.State.BurningUntil = nowMs + 15*60*1000
		}

		evID, _ := generateID("ev_")
		store.CombatEvents = append(store.CombatEvents, CombatEvent{
			ID:         evID,
			Type:       "base_destroyed",
			AttackerID: b.ID,
			TargetID:   target.ID,
			TargetName: target.Username,
			HP:         target.State.BaseHP,
			Timestamp:  nowMs,
		})

		// إرجاع سفن الدعم المتبقية لأصحابها بعد انتهاء المعركة
		remReinforcements := make([]Reinforcement, 0, len(store.Reinforcements))
		for _, rf := range store.Reinforcements {
			if rf.TargetID == target.ID {
				if rf.ShipCount > 0 {
					if rfOwner := findUserLocked(rf.OwnerID, ""); rfOwner != nil {
						dist := math.Hypot(float64(rfOwner.State.BaseX-target.State.BaseX), float64(rfOwner.State.BaseY-target.State.BaseY))
						retMs := int64(math.Max(3000, (dist/MarchSpeedUnitsPerSec)*1000.0))
						retID, _ := generateID("ret_")
						store.Marches = append(store.Marches, March{
							ID:             retID,
							Kind:           "return",
							OwnerID:        rfOwner.ID,
							OwnerName:      rfOwner.Username,
							AllianceID:     rfOwner.State.AllianceID,
							AllianceTag:    rfOwner.State.AllianceTag,
							FromX:          float64(target.State.BaseX),
							FromY:          float64(target.State.BaseY),
							ToX:            float64(rfOwner.State.BaseX),
							ToY:            float64(rfOwner.State.BaseY),
							TargetUserID:   rfOwner.ID,
							TargetUsername: rfOwner.Username,
							ShipCount:      rf.ShipCount,
							StartTime:      nowMs,
							ArriveTime:     nowMs + retMs,
							Status:         "moving",
						})
					}
				}
				continue
			}
			remReinforcements = append(remReinforcements, rf)
		}
		store.Reinforcements = remReinforcements

		defShipsDestroyed := b.InitialDefShip - totalDefAfter
		if defShipsDestroyed < 0 {
			defShipsDestroyed = 0
		}
		totalAttLost := b.InitialAttShip - b.AttackerShips
		if totalAttLost < 0 {
			totalAttLost = 0
		}

		lootPearlsTotal := 0
		lootFuelTotal := 0
		if attackersWon {
			lootPearlsTotal = int(math.Min(float64(target.State.Pearls), float64(target.State.Pearls)*0.30))
			lootFuelTotal = int(math.Min(target.State.Fuel, target.State.Fuel*0.30))
			target.State.Pearls -= lootPearlsTotal
			target.State.Fuel -= float64(lootFuelTotal)
		}

		totalContribShips := 0
		for _, c := range b.Contributors {
			totalContribShips += c.ShipCount
		}
		if totalContribShips <= 0 {
			totalContribShips = 1
		}
		pearlsShares := make([]int, len(b.Contributors))
		fuelShares := make([]int, len(b.Contributors))
		remPearls := lootPearlsTotal
		remFuel := lootFuelTotal
		for idx, c := range b.Contributors {
			shareRatio := float64(c.ShipCount) / float64(totalContribShips)
			pShare := int(math.Floor(float64(lootPearlsTotal) * shareRatio))
			fShare := int(math.Floor(float64(lootFuelTotal) * shareRatio))
			pearlsShares[idx] = pShare
			fuelShares[idx] = fShare
			remPearls -= pShare
			remFuel -= fShare
		}
		for idx := 0; idx < len(b.Contributors) && (remPearls > 0 || remFuel > 0); idx++ {
			if remPearls > 0 {
				pearlsShares[idx]++
				remPearls--
			}
			if remFuel > 0 {
				fuelShares[idx]++
				remFuel--
			}
		}

		memberNames := make([]string, 0, len(b.Contributors))
		for _, c := range b.Contributors {
			memberNames = append(memberNames, c.Username)
		}
		membersText := strings.Join(memberNames, "، ")

		for idx, c := range b.Contributors {
			owner := findUserLocked(c.UserID, "")
			if owner == nil {
				continue
			}
			owner.State.WarsCount++

			pearlsEach := pearlsShares[idx]
			fuelEach := fuelShares[idx]
			contribPct := int(math.Round((float64(c.ShipCount) / float64(totalContribShips)) * 100.0))

			ratio := float64(c.ShipCount) / math.Max(1, float64(b.InitialAttShip))
			lostHere := int(math.Round(float64(totalAttLost) * ratio))
			if lostHere > c.ShipCount {
				lostHere = c.ShipCount
			}
			surviving := c.ShipCount - lostHere
			owner.State.ShipsLost += lostHere

			salvagePearls := 0
			if isUserGeneralLocked(owner) && lostHere > 0 {
				salvagePearls = int(math.Max(1, math.Round(float64(lostHere)*0.03*float64(PearlPerShip))))
				owner.State.Pearls += salvagePearls
			}

			if attackersWon {
				owner.State.Pearls += pearlsEach
				owner.State.Fuel += float64(fuelEach)
				addXPLocked(owner, 45+defShipsDestroyed*10)
			} else {
				addXPLocked(owner, 15)
			}

			if surviving > 0 {
				dist := math.Hypot(float64(owner.State.BaseX-target.State.BaseX), float64(owner.State.BaseY-target.State.BaseY))
				retMs := int64(math.Max(3500, (dist/MarchSpeedUnitsPerSec)*1000.0))
				retID, _ := generateID("ret_")
				store.Marches = append(store.Marches, March{
					ID:             retID,
					Kind:           "return",
					OwnerID:        owner.ID,
					OwnerName:      owner.Username,
					AllianceID:     owner.State.AllianceID,
					AllianceTag:    owner.State.AllianceTag,
					FromX:          float64(target.State.BaseX),
					FromY:          float64(target.State.BaseY),
					ToX:            float64(owner.State.BaseX),
					ToY:            float64(owner.State.BaseY),
					TargetUserID:   owner.ID,
					TargetUsername: owner.Username,
					ShipCount:      surviving,
					StartTime:      nowMs,
					ArriveTime:     nowMs + retMs,
					Status:         "moving",
				})
			}

			if attackersWon {
				title := fmt.Sprintf("نصر بحري ساحق ضد %s", target.Username)
				rallyNote := ""
				if b.IsRally {
					rallyNote = fmt.Sprintf("انتصرت مع أفراد حلفك (%s) وتم تقسيم الغنائم بعدالة حسب مساهمة سفنك (%d سفينة • %d%%)!\n", membersText, c.ShipCount, contribPct)
				}
				plain := fmt.Sprintf(
					"مبارك لك الفوز!\n%s"+
						"• الخصم المهزوم: %s\n"+
						"• اللؤلؤ البحري الذي جنيته: +%d\n"+
						"• النفط الذي جنيته: +%d\n"+
						"• سفن العدو المحطمة: %d\n"+
						"• سفنك التي خسرتها: %d\n"+
						"• السفن العائدة لقاعدتك: %d",
					rallyNote, target.Username, pearlsEach, fuelEach, defShipsDestroyed, lostHere, surviving,
				)
				html := fmt.Sprintf(
					"<p><strong>مبارك لك الفوز على القائد %s!</strong></p><p>%s</p>"+
						"<ul><li>اللؤلؤ المكتسب: <b>+%d</b></li><li>النفط المكتسب: <b>+%d</b></li>"+
						"<li>سفن العدو المحطمة: <b>%d</b></li><li>خسائرك: <b>%d</b></li><li>العائدة للقاعدة: <b>%d</b></li></ul>",
					target.Username, rallyNote, pearlsEach, fuelEach, defShipsDestroyed, lostHere, surviving,
				)
				addMailToUserLocked(owner, "wars", "win", title, "قيادة الأسطول", plain, html)
			} else {
				title := fmt.Sprintf("تقرير معركة ضد %s", target.Username)
				plain := fmt.Sprintf(
					"تصدى القائد %s للهجوم.\n• سفن العدو المحطمة: %d\n• سفنك المفقودة: %d\n• السفن العائدة: %d",
					target.Username, defShipsDestroyed, lostHere, surviving,
				)
				addMailToUserLocked(owner, "wars", "lose", title, "قيادة الأسطول", plain, "<p>"+plain+"</p>")
			}
		}

		// تحرير الجواسيس الأسرى عند انتصار المهاجمين في الحرب
		if attackersWon {
			for ci := range store.CapturedSpies {
				cs := &store.CapturedSpies[ci]
				if cs.Released || cs.TargetID != target.ID {
					continue
				}
				isRescuer := cs.AttackerID == b.AttackerID
				if !isRescuer {
					for _, c := range b.Contributors {
						if c.UserID == cs.AttackerID {
							isRescuer = true
							break
						}
					}
				}
				if isRescuer {
					cs.Released = true
					if spyOwner := findUserLocked(cs.AttackerID, ""); spyOwner != nil {
						rMsg := fmt.Sprintf("⚔️ عملية إنقاذ بطولية! بعد انتصارك في المعركة على (%s)، تم تحرير جاسوسك الأسير بنجاح وعاد للعمل فوراً!", target.Username)
						addMailToUserLocked(spyOwner, "wars", "win", "🔓 تحرير الجاسوس الأسير في المعركة!", "قيادة الاستخبارات", rMsg, "<p>"+rMsg+"</p>")
					}
				}
			}
		}

		// تسجيل المعركة في سجل حروب الحلف (للمدافع والمهاجم إذا كانا في أحلاف)
		attOut := "lose"
		defOut := "win"
		if attackersWon {
			attOut = "win"
			defOut = "lose"
		}
		warID, _ := generateID("war_")
		warEntry := AllianceWarLog{
			ID:              warID,
			AttackerID:      b.AttackerID,
			AttackerName:    b.AttackerName,
			AttackerCoords:  fmt.Sprintf("X:%d | Y:%d", b.AttackerX, b.AttackerY),
			AttackerOutcome: attOut,
			DefenderID:      target.ID,
			DefenderName:    target.Username,
			DefenderCoords:  fmt.Sprintf("X:%d | Y:%d", target.State.BaseX, target.State.BaseY),
			DefenderOutcome: defOut,
			IsRally:         b.IsRally,
			ExecutedAt:      time.Now().UTC().Format("2006-01-02 15:04:05"),
			TimestampMs:     nowMs,
		}
		if b.AllianceID != "" {
			appendWarLogToAllianceLocked(b.AllianceID, warEntry)
		}
		if target.State.AllianceID != "" && target.State.AllianceID != b.AllianceID {
			appendWarLogToAllianceLocked(target.State.AllianceID, warEntry)
		}

		target.State.WarsCount++
		defTitle := fmt.Sprintf("تقرير دفاع عن القاعدة ضد %s", membersText)
		defOutcome := "win"
		if attackersWon {
			defOutcome = "lose"
		}
		defStatusStr := "تم صد الهجوم بنجاح"
		if attackersWon {
			defStatusStr = "تم اختراق القاعدة"
		}
		defPlain := fmt.Sprintf(
			"تعرضت قاعدتك لهجوم من (%s).\n• النتيجة: %s\n• السفن المهاجمة المدمرة: %d\n• سفنك المفقودة: %d\n• اللؤلؤ المنهوب: -%d\n• النفط المنهوب: -%d",
			membersText, defStatusStr,
			totalAttLost, defShipsDestroyed, lootPearlsTotal, lootFuelTotal,
		)
		addMailToUserLocked(target, "wars", defOutcome, defTitle, "دفاع القاعدة", defPlain, "<p>"+defPlain+"</p>")

		target.State.BaseHP = target.State.BaseMaxHP
	}

	store.Battles = remaining
	if len(store.CombatEvents) > 250 {
		store.CombatEvents = store.CombatEvents[len(store.CombatEvents)-250:]
	}
	if changed {
		_ = saveStoreLocked()
	}
}

func startPhysicsTicker() {
	go func() {
		ticker := time.NewTicker(ShipTickMs * time.Millisecond)
		saveTicker := time.NewTicker(60 * time.Second)
		for {
			select {
			case <-ticker.C:
				nowMs := time.Now().UnixMilli()
				store.mu.Lock()
				for i := range store.Users {
					u := &store.Users[i]
					if u.State.Ship.State == ShipStateBuilding && u.State.Ship.BuildEnd > 0 && nowMs >= u.State.Ship.BuildEnd {
						completeBuildLocked(u)
					}
				}
				processAllianceUpgradesLocked(nowMs)
				processSpyMissionsLocked(nowMs)
				processIntelRalliesLocked(nowMs)
				processCapturedSpiesLocked(nowMs)
				processSalariesLocked(nowMs)
				processRalliesLocked(nowMs)
				processMarchesLocked(nowMs)
				processBattlesLocked(nowMs)
				store.mu.Unlock()
			case <-saveTicker.C:
				store.mu.Lock()
				_ = saveStoreLocked()
				store.mu.Unlock()
			}
		}
	}()
}

// ============ بناء السفن (حتى 4 سفن كحد أقصى في الدفعة) ============
func handleShipBuild(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	username := strings.TrimSpace(r.URL.Query().Get("username"))
	countStr := strings.TrimSpace(r.URL.Query().Get("count"))
	count := 1
	if countStr != "" {
		if c, err := strconv.Atoi(countStr); err == nil {
			count = c
		}
	}
	if count < 1 {
		count = 1
	}
	if count > MaxBuildBatch {
		count = MaxBuildBatch
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(id, username)
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	if u.State.Ship.State == ShipStateBuilding {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "هناك سفن قيد البناء حالياً، انتظر الانتهاء أو سرّع باللؤلؤ"})
		return
	}

	techs := getAllianceTechsForUserLocked(u)
	speedDiscount := float64(techs.BuildSpeed) * 0.08
	if speedDiscount > 0.50 {
		speedDiscount = 0.50
	}
	if isUserGeneralLocked(u) {
		speedDiscount += 0.05
	}
	effectiveDuration := int64(float64(BuildDurationMs) * (1.0 - speedDiscount))

	now := time.Now().UnixMilli()
	u.State.Ship.State = ShipStateBuilding
	u.State.Ship.BuildEnd = now + effectiveDuration
	u.State.BuildBatchCount = count
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "ship": u.State.Ship,
		"buildBatchCount": u.State.BuildBatchCount,
		"shipCount":       u.State.ShipCount,
		"pearls":          u.State.Pearls,
	})
}

func handleShipSpeedUp(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	username := strings.TrimSpace(r.URL.Query().Get("username"))

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(id, username)
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	if u.State.Ship.State != ShipStateBuilding {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا توجد سفينة قيد البناء"})
		return
	}

	batch := u.State.BuildBatchCount
	if batch <= 0 {
		batch = 1
	}
	techs := getAllianceTechsForUserLocked(u)
	costDiscount := float64(techs.BuildCost) * 0.06
	if costDiscount > 0.45 {
		costDiscount = 0.45
	}
	cost := int(math.Max(1, math.Round(float64(batch*SpeedupPearlPer)*(1.0-costDiscount))))

	if u.State.Pearls < cost {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": fmt.Sprintf("تحتاج إلى %d لؤلؤة بحرية للتسريع!", cost),
		})
		return
	}
	u.State.Pearls -= cost
	completeBuildLocked(u)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "ship": u.State.Ship,
		"shipCount": u.State.ShipCount, "shipsBuilt": u.State.ShipsBuilt, "pearls": u.State.Pearls,
	})
}

func handleCombatEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	cutoff := time.Now().UnixMilli() - 15000
	store.mu.RLock()
	defer store.mu.RUnlock()

	recent := make([]CombatEvent, 0)
	for _, ev := range store.CombatEvents {
		if ev.Timestamp >= cutoff {
			recent = append(recent, ev)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "events": recent})
}

// ============ نظام الأحلاف (Alliances) ============
func handleAlliancesList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	userID := strings.TrimSpace(r.URL.Query().Get("userId"))
	store.mu.RLock()
	defer store.mu.RUnlock()

	var myAlliance *Alliance
	var myMembers []map[string]any
	myRole := ""

	if userID != "" {
		if u := findUserLocked(userID, ""); u != nil && u.State.AllianceID != "" {
			if al := findAllianceLocked(u.State.AllianceID); al != nil {
				alCopy := *al
				myAlliance = &alCopy
				myRole = getMemberRoleLocked(al, u.ID)
				isViewerLeader := u.ID == al.LeaderID
				for _, mid := range al.MemberIDs {
					if mem := findUserLocked(mid, ""); mem != nil {
						role := getMemberRoleLocked(al, mem.ID)
						memObj := map[string]any{
							"id":        mem.ID,
							"username":  mem.Username,
							"level":     mem.State.Level,
							"baseX":     mem.State.BaseX,
							"baseY":     mem.State.BaseY,
							"shipCount": mem.State.ShipCount,
							"isLeader":  mem.ID == al.LeaderID,
							"role":      role,
							"roleLabel": getRoleLabel(role),
							"priority":  getRolePriority(role),
						}
						if isViewerLeader {
							if rec, ok := al.IntelAgents[mem.ID]; ok {
								memObj["isIntel"] = true
								memObj["isChiefIntel"] = rec.IsChief
								memObj["intelSalary12h"] = calcIntelSalaryPearls(mem)
								memObj["personalTechs"] = mem.State.PersonalTechs
							} else {
								memObj["isIntel"] = false
							}
							if role == RoleGeneral {
								memObj["generalSalary3d"] = calcGeneralSalaryPearls(mem)
							}
							if debt := al.SalaryDebts[mem.ID]; debt > 0 {
								memObj["salaryDebt"] = debt
							}
						}
						myMembers = append(myMembers, memObj)
					}
				}
				sort.Slice(myMembers, func(i, j int) bool {
					pi, _ := myMembers[i]["priority"].(int)
					pj, _ := myMembers[j]["priority"].(int)
					return pi > pj
				})
			}
		}
	}

	// الدعوات الموجهة للاعب (إذا لم يكن منضماً لحلف)
	myInvites := make([]AllianceInvite, 0)
	if userID != "" {
		for _, inv := range store.AllianceInvites {
			if inv.TargetID == userID {
				myInvites = append(myInvites, inv)
			}
		}
	}

	if myAlliance != nil {
		// البحث عن الهجمات القادمة حالياً على أعضاء الحلف
		incomingAttacks := make([]map[string]any, 0)
		for _, m := range store.Marches {
			if m.Status == "moving" && (m.Kind == "solo_attack" || m.Kind == "rally_attack") {
				tgt := findUserLocked(m.TargetUserID, "")
				if tgt != nil && tgt.State.AllianceID == myAlliance.ID && m.AllianceID != myAlliance.ID {
					incomingAttacks = append(incomingAttacks, map[string]any{
						"marchId":      m.ID,
						"attackerId":   m.OwnerID,
						"attackerName": m.OwnerName,
						"attackerTag":  m.AllianceTag,
						"fromX":        m.FromX,
						"fromY":        m.FromY,
						"targetId":     tgt.ID,
						"targetName":   tgt.Username,
						"targetX":      tgt.State.BaseX,
						"targetY":      tgt.State.BaseY,
						"shipCount":    m.ShipCount,
						"arriveTime":   m.ArriveTime,
						"isRally":      m.Kind == "rally_attack",
					})
				}
			}
		}

		// قائمة المتبرعين مرتبة من الأكثر للأقل
		type donorRank struct {
			UserID   string `json:"userId"`
			Username string `json:"username"`
			Total    int    `json:"total"`
		}
		leaderboard := make([]donorRank, 0)
		for uid, total := range myAlliance.DonationTotals {
			uname := uid
			if mem := findUserLocked(uid, ""); mem != nil {
				uname = mem.Username
			}
			leaderboard = append(leaderboard, donorRank{UserID: uid, Username: uname, Total: total})
		}
		sort.Slice(leaderboard, func(i, j int) bool {
			return leaderboard[i].Total > leaderboard[j].Total
		})

		myIsIntel := false
		myIsChiefIntel := false
		viewerUser := findUserLocked(userID, "")
		if viewerUser != nil {
			var rec IntelAgentRecord
			myIsIntel, _, rec = isUserIntelLocked(viewerUser)
			myIsChiefIntel = rec.IsChief
		}
		mySpyOrders := make([]SpyOrder, 0)
		for _, ord := range store.SpyOrders {
			if ord.AllianceID == myAlliance.ID {
				if viewerUser != nil && (viewerUser.ID == myAlliance.LeaderID || ord.InformantID == viewerUser.ID) {
					mySpyOrders = append(mySpyOrders, ord)
				}
			}
		}
		myIntelRallies := make([]IntelRally, 0)
		for _, ir := range store.IntelRallies {
			if !ir.Completed && ir.AllianceID == myAlliance.ID && (viewerUser != nil && (viewerUser.ID == myAlliance.LeaderID || myIsIntel)) {
				myIntelRallies = append(myIntelRallies, ir)
			}
		}
		intelCount := len(myAlliance.IntelAgents)
		mySalaryDebt := 0
		if viewerUser != nil && myAlliance.SalaryDebts != nil {
			mySalaryDebt = myAlliance.SalaryDebts[viewerUser.ID]
		}
		// إخفاء قائمة الوكلاء السريين والديون التفصيلية عن الأعضاء العاديين
		if viewerUser == nil || viewerUser.ID != myAlliance.LeaderID {
			myAlliance.IntelAgents = nil
			myAlliance.SalaryDebts = nil
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":               true,
			"inAlliance":       true,
			"alliance":         myAlliance,
			"myRole":           myRole,
			"myRoleLabel":      getRoleLabel(myRole),
			"myIsIntel":        myIsIntel,
			"myIsChiefIntel":   myIsChiefIntel,
			"intelCount":       intelCount,
			"maxIntelCount":    MaxIntelAgents,
			"spyOrders":        mySpyOrders,
			"intelRallies":     myIntelRallies,
			"members":          myMembers,
			"mySalaryDebt":     mySalaryDebt,
			"incomingAttacks":  incomingAttacks,
			"donorLeaderboard": leaderboard,
		})
		return
	}

	list := make([]map[string]any, 0, len(store.Alliances))
	for _, al := range store.Alliances {
		list = append(list, map[string]any{
			"id":          al.ID,
			"name":        al.Name,
			"tag":         al.Tag,
			"description": al.Description,
			"leaderId":    al.LeaderID,
			"leaderName":  al.LeaderName,
			"memberCount": len(al.MemberIDs),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"inAlliance": false,
		"alliances":  list,
		"invites":    myInvites,
	})
}

func handleAllianceCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID      string `json:"userId"`
		Name        string `json:"name"`
		Tag         string `json:"tag"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	name := strings.TrimSpace(req.Name)
	tag := strings.ToUpper(strings.TrimSpace(req.Tag))
	desc := strings.TrimSpace(req.Description)

	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "أدخل اسم الحلف"})
		return
	}
	if !allianceTagRegex.MatchString(tag) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "رمز اختصار الحلف يجب أن يكون 3 رموز من أحرف A-Z أو أرقام 0-9 فقط!"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	if u.State.AllianceID != "" {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "أنت منضم لحلف بالفعل!"})
		return
	}

	for _, al := range store.Alliances {
		if strings.EqualFold(al.Tag, tag) {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "رمز الاختصار مستخدم بالفعل لحلف آخر!"})
			return
		}
		if strings.EqualFold(al.Name, name) {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "اسم الحلف مستخدم بالفعل!"})
			return
		}
	}

	alID, _ := generateID("al_")
	al := Alliance{
		ID:             alID,
		Name:           name,
		Tag:            tag,
		Description:    desc,
		LeaderID:       u.ID,
		LeaderName:     u.Username,
		MemberIDs:      []string{u.ID},
		MemberRoles:    map[string]string{u.ID: RoleLeader},
		TreasuryPearls: 0,
		Donations:      []AllianceDonation{},
		DonationTotals: map[string]int{},
		SalaryDebts:    map[string]int{},
		WarLogs:        []AllianceWarLog{},
		CreatedAt:      time.Now().UTC().Format(time.RFC3339),
	}
	store.Alliances = append(store.Alliances, al)
	u.State.AllianceID = al.ID
	u.State.AllianceTag = al.Tag
	u.State.AllianceName = al.Name
	_ = saveStoreLocked()

	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "alliance": al})
}

func joinAllianceLocked(u *UserRecord, al *Alliance) {
	al.MemberIDs = append(al.MemberIDs, u.ID)
	if al.MemberRoles == nil {
		al.MemberRoles = map[string]string{}
	}
	al.MemberRoles[u.ID] = RoleMember
	u.State.AllianceID = al.ID
	u.State.AllianceTag = al.Tag
	u.State.AllianceName = al.Name

	// حذف جميع الدعوات المعلقة لهذا اللاعب
	filtered := make([]AllianceInvite, 0)
	for _, inv := range store.AllianceInvites {
		if inv.TargetID != u.ID {
			filtered = append(filtered, inv)
		}
	}
	store.AllianceInvites = filtered
}

func handleAllianceJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID     string `json:"userId"`
		AllianceID string `json:"allianceId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	if u.State.AllianceID != "" {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "أنت منضم لحلف بالفعل!"})
		return
	}

	al := findAllianceLocked(strings.TrimSpace(req.AllianceID))
	if al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحلف غير موجود"})
		return
	}

	joinAllianceLocked(u, al)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alliance": al})
}

func removeMemberFromAllianceLocked(al *Alliance, target *UserRecord) {
	newMembers := make([]string, 0, len(al.MemberIDs))
	for _, mid := range al.MemberIDs {
		if mid != target.ID {
			newMembers = append(newMembers, mid)
		}
	}
	delete(al.MemberRoles, target.ID)

	if len(newMembers) == 0 {
		for i := range store.Alliances {
			if store.Alliances[i].ID == al.ID {
				store.Alliances = append(store.Alliances[:i], store.Alliances[i+1:]...)
				break
			}
		}
	} else {
		al.MemberIDs = newMembers
		if al.LeaderID == target.ID {
			if nextLeader := findUserLocked(newMembers[0], ""); nextLeader != nil {
				al.LeaderID = nextLeader.ID
				al.LeaderName = nextLeader.Username
				al.MemberRoles[nextLeader.ID] = RoleLeader
			}
		}
	}

	target.State.AllianceID = ""
	target.State.AllianceTag = ""
	target.State.AllianceName = ""
}

func handleAllianceLeave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID string `json:"userId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	if u.State.AllianceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "أنت لست منضماً لأي حلف"})
		return
	}

	if al := findAllianceLocked(u.State.AllianceID); al != nil {
		removeMemberFromAllianceLocked(al, u)
	} else {
		u.State.AllianceID = ""
		u.State.AllianceTag = ""
		u.State.AllianceName = ""
	}
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleAllianceUpdateInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID      string `json:"userId"`
		Name        string `json:"name"`
		Tag         string `json:"tag"`
		Description string `json:"description"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	name := strings.TrimSpace(req.Name)
	tag := strings.ToUpper(strings.TrimSpace(req.Tag))
	desc := strings.TrimSpace(req.Description)

	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "أدخل اسم الحلف"})
		return
	}
	if !allianceTagRegex.MatchString(tag) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "الاختصار يجب أن يكون 3 رموز (A-Z أو 0-9 فقط)"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	al := getUserAllianceLocked(u)
	if u == nil || al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحلف غير موجود"})
		return
	}
	role := getMemberRoleLocked(al, u.ID)
	if role != RoleLeader && role != RoleDeputy {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "هذه الميزة مقتصرة على القائد والعضو النائب فقط"})
		return
	}

	for _, other := range store.Alliances {
		if other.ID == al.ID {
			continue
		}
		if strings.EqualFold(other.Tag, tag) {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "رمز الاختصار مستخدم بالفعل لحلف آخر"})
			return
		}
		if strings.EqualFold(other.Name, name) {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "اسم الحلف مستخدم بالفعل"})
			return
		}
	}

	al.Name = name
	al.Tag = tag
	al.Description = desc
	for _, mid := range al.MemberIDs {
		if mem := findUserLocked(mid, ""); mem != nil {
			mem.State.AllianceName = name
			mem.State.AllianceTag = tag
		}
	}
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alliance": al})
}

func handleAllianceMemberRole(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ActorID  string `json:"actorId"`
		TargetID string `json:"targetId"`
		Role     string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	if req.Role != RoleMember && req.Role != RoleAdvanced && req.Role != RoleCertified && req.Role != RoleDeputy && req.Role != RoleGeneral {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "رتبة غير صالحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	actor := findUserLocked(strings.TrimSpace(req.ActorID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(actor)
	if actor == nil || target == nil || al == nil || target.State.AllianceID != al.ID {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "العضو أو الحلف غير موجود"})
		return
	}
	if al.LeaderID != actor.ID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط قائد الحلف يمكنه ترقية أو تغيير رتب الأعضاء"})
		return
	}
	if target.ID == al.LeaderID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا يمكن تغيير رتبة القائد"})
		return
	}

	if al.MemberRoles == nil {
		al.MemberRoles = map[string]string{}
	}
	if req.Role == RoleGeneral {
		if _, isIntel := al.IntelAgents[target.ID]; isIntel {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "مستحيل! هذا العضو معيّن كمخبر معتمد ولا يمكن أن يكون جنرالاً ومخبراً في نفس الوقت"})
			return
		}
		for mid, rName := range al.MemberRoles {
			if rName == RoleGeneral && mid != target.ID {
				genUser := findUserLocked(mid, "")
				genName := mid
				if genUser != nil {
					genName = genUser.Username
				}
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": fmt.Sprintf("يوجد جنرال معين بالفعل (%s)، قم بتغيير رتبته أولاً", genName)})
				return
			}
		}
		if target.State.LastGeneralPay == 0 {
			target.State.LastGeneralPay = time.Now().UnixMilli()
		}
	}
	al.MemberRoles[target.ID] = req.Role
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "role": req.Role, "roleLabel": getRoleLabel(req.Role)})
}

func handleAllianceKick(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ActorID  string `json:"actorId"`
		TargetID string `json:"targetId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	actor := findUserLocked(strings.TrimSpace(req.ActorID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(actor)
	if actor == nil || target == nil || al == nil || target.State.AllianceID != al.ID {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "العضو أو الحلف غير موجود"})
		return
	}
	if actor.ID == target.ID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا يمكنك طرد نفسك، استخدم زر الخروج"})
		return
	}

	actorRole := getMemberRoleLocked(al, actor.ID)
	if actorRole != RoleLeader && actorRole != RoleDeputy {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "ليست لديك صلاحية الطرد"})
		return
	}
	if actorRole == RoleDeputy && target.ID == al.LeaderID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "لا يمكن للنائب طرد قائد الحلف"})
		return
	}

	removeMemberFromAllianceLocked(al, target)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleAllianceInviteSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		InviterID string `json:"inviterId"`
		TargetID  string `json:"targetId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	inviter := findUserLocked(strings.TrimSpace(req.InviterID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(inviter)
	if inviter == nil || target == nil || al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "اللاعب أو الحلف غير موجود"})
		return
	}
	role := getMemberRoleLocked(al, inviter.ID)
	if role != RoleLeader && role != RoleDeputy {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط القائد والنائب يمكنهما إرسال دعوات الحلف"})
		return
	}
	if target.State.AllianceID != "" {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "هذا اللاعب منضم لحلف بالفعل"})
		return
	}

	for _, inv := range store.AllianceInvites {
		if inv.AllianceID == al.ID && inv.TargetID == target.ID {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "تم إرسال دعوة لهذا اللاعب مسبقاً"})
			return
		}
	}

	invID, _ := generateID("inv_")
	invite := AllianceInvite{
		ID:           invID,
		AllianceID:   al.ID,
		AllianceName: al.Name,
		AllianceTag:  al.Tag,
		MemberCount:  len(al.MemberIDs),
		InviterID:    inviter.ID,
		InviterName:  inviter.Username,
		TargetID:     target.ID,
		CreatedAt:    time.Now().UnixMilli(),
	}
	store.AllianceInvites = append(store.AllianceInvites, invite)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "invite": invite})
}

func handleAllianceInviteRespond(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID   string `json:"userId"`
		InviteID string `json:"inviteId"`
		Action   string `json:"action"` // "accept" | "reject"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}

	var found *AllianceInvite
	for i := range store.AllianceInvites {
		if store.AllianceInvites[i].ID == req.InviteID && store.AllianceInvites[i].TargetID == u.ID {
			cp := store.AllianceInvites[i]
			found = &cp
			break
		}
	}
	if found == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الدعوة غير موجودة"})
		return
	}

	if req.Action == "accept" {
		if u.State.AllianceID != "" {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "أنت منضم لحلف بالفعل!"})
			return
		}
		al := findAllianceLocked(found.AllianceID)
		if al == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحلف لم يعد موجوداً"})
			return
		}
		joinAllianceLocked(u, al)
		_ = saveStoreLocked()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "joined": true, "alliance": al})
		return
	}

	// رفض / حذف الدعوة
	filtered := make([]AllianceInvite, 0, len(store.AllianceInvites))
	for _, inv := range store.AllianceInvites {
		if inv.ID != req.InviteID {
			filtered = append(filtered, inv)
		}
	}
	store.AllianceInvites = filtered
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "joined": false})
}

func handleAllianceDonate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID string `json:"userId"`
		Amount int    `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	if req.Amount <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "أدخل كمية لؤلؤ صالحة للتبرع"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	al := getUserAllianceLocked(u)
	if u == nil || al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "يجب أن تكون منضماً لحلف للتبرع"})
		return
	}
	if u.State.Pearls < req.Amount {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "رصيدك من اللؤلؤ البحري غير كافٍ"})
		return
	}

	u.State.Pearls -= req.Amount
	al.TreasuryPearls += req.Amount
	if al.DonationTotals == nil {
		al.DonationTotals = map[string]int{}
	}
	al.DonationTotals[u.ID] += req.Amount
	donID, _ := generateID("don_")
	al.Donations = append([]AllianceDonation{{
		ID:        donID,
		UserID:    u.ID,
		Username:  u.Username,
		Amount:    req.Amount,
		Timestamp: time.Now().UTC().Format("2006-01-02 15:04"),
	}}, al.Donations...)
	if len(al.Donations) > 100 {
		al.Donations = al.Donations[:100]
	}

	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"pearls":         u.State.Pearls,
		"treasuryPearls": al.TreasuryPearls,
	})
}

func handleAllianceTechUpgrade(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID  string `json:"userId"`
		TechKey string `json:"techKey"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	al := getUserAllianceLocked(u)
	if u == nil || al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحلف غير موجود"})
		return
	}
	role := getMemberRoleLocked(al, u.ID)
	if role != RoleLeader && role != RoleDeputy {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "الترقية مقتصرة على قائد الحلف والعضو النائب فقط"})
		return
	}
	if al.ActiveUpgrade != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "يوجد تطوير تقنية قيد التنفيذ حالياً، انتظر اكتماله"})
		return
	}

	curLvl := 0
	switch req.TechKey {
	case "rallySpeed":
		curLvl = al.Techs.RallySpeed
	case "buildSpeed":
		curLvl = al.Techs.BuildSpeed
	case "battleCost":
		curLvl = al.Techs.BattleCost
	case "buildCost":
		curLvl = al.Techs.BuildCost
	case "soloSpeed":
		curLvl = al.Techs.SoloSpeed
	case "intelStealth":
		curLvl = al.Techs.IntelStealth
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "تقنية غير معروفة"})
		return
	}

	if curLvl >= MaxTechLevel {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "هذه التقنية وصلت للحد الأقصى (المستوى 5)"})
		return
	}

	nextLvl := curLvl + 1
	_, _, pearlCost, durMs, ok := getTechConfig(req.TechKey, nextLvl)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "بيانات التقنية غير صالحة"})
		return
	}

	if al.TreasuryPearls < pearlCost {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"ok":    false,
			"error": fmt.Sprintf("خزينة الحلف لا تكفي! المطلوب %d لؤلؤة (تبرعوا لخزينة الحلف أولاً)", pearlCost),
		})
		return
	}

	al.TreasuryPearls -= pearlCost
	nowMs := time.Now().UnixMilli()
	al.ActiveUpgrade = &AllianceTechUpgrade{
		TechKey:     req.TechKey,
		TargetLevel: nextLvl,
		StartedAt:   nowMs,
		EndAt:       nowMs + durMs,
		StartedBy:   u.Username,
	}
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"activeUpgrade":  al.ActiveUpgrade,
		"treasuryPearls": al.TreasuryPearls,
	})
}

func handleAllianceReinforce(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		SenderID  string `json:"senderId"`
		TargetID  string `json:"targetId"`
		ShipCount int    `json:"shipCount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	sender := findUserLocked(strings.TrimSpace(req.SenderID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	if sender == nil || target == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "اللاعب أو الهدف غير موجود"})
		return
	}
	if sender.ID == target.ID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا يمكنك إرسال دعم لنفسك"})
		return
	}
	if sender.State.AllianceID == "" || sender.State.AllianceID != target.State.AllianceID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "يمكنك إرسال الدعم لأعضاء حلفك فقط"})
		return
	}
	if req.ShipCount <= 0 || req.ShipCount > sender.State.ShipCount {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "عدد السفن غير متاح في أسطولك"})
		return
	}

	sender.State.ShipCount -= req.ShipCount
	nowMs := time.Now().UnixMilli()
	dist := math.Hypot(float64(target.State.BaseX-sender.State.BaseX), float64(target.State.BaseY-sender.State.BaseY))
	travelMs := int64(math.Max(3000, (dist/MarchSpeedUnitsPerSec)*1000.0))

	mrcID, _ := generateID("mrc_")
	march := March{
		ID:             mrcID,
		Kind:           "reinforce",
		OwnerID:        sender.ID,
		OwnerName:      sender.Username,
		AllianceID:     sender.State.AllianceID,
		AllianceTag:    sender.State.AllianceTag,
		FromX:          float64(sender.State.BaseX),
		FromY:          float64(sender.State.BaseY),
		ToX:            float64(target.State.BaseX),
		ToY:            float64(target.State.BaseY),
		TargetUserID:   target.ID,
		TargetUsername: target.Username,
		ShipCount:      req.ShipCount,
		StartTime:      nowMs,
		ArriveTime:     nowMs + travelMs,
		Status:         "moving",
	}
	store.Marches = append(store.Marches, march)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "march": march, "shipCount": sender.State.ShipCount,
	})
}

// ============ الرسائل المباشرة والإبلاغات ============
func handleDirectMessagesGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	u1 := strings.TrimSpace(r.URL.Query().Get("user1"))
	u2 := strings.TrimSpace(r.URL.Query().Get("user2"))

	store.mu.RLock()
	defer store.mu.RUnlock()

	msgs := make([]DirectMessage, 0)
	for _, m := range store.Messages {
		if (m.FromID == u1 && m.ToID == u2) || (m.FromID == u2 && m.ToID == u1) {
			msgs = append(msgs, m)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messages": msgs})
}

func handleDirectMessagesSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		FromID string `json:"fromId"`
		ToID   string `json:"toId"`
		Text   string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "اكتب رسالة أولاً"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	fromUser := findUserLocked(strings.TrimSpace(req.FromID), "")
	toUser := findUserLocked(strings.TrimSpace(req.ToID), "")
	if fromUser == nil || toUser == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "أحد اللاعبين غير موجود"})
		return
	}

	msgID, _ := generateID("dm_")
	dm := DirectMessage{
		ID:        msgID,
		FromID:    fromUser.ID,
		FromName:  fromUser.Username,
		ToID:      toUser.ID,
		ToName:    toUser.Username,
		Text:      text,
		Timestamp: time.Now().UnixMilli(),
		TimeStr:   time.Now().UTC().Format("15:04"),
	}
	store.Messages = append(store.Messages, dm)
	if len(store.Messages) > 1000 {
		store.Messages = store.Messages[len(store.Messages)-1000:]
	}
	_ = saveStoreLocked()
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "message": dm})
}

func handleReportSubmit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ReporterID  string `json:"reporterId"`
		TargetID    string `json:"targetId"`
		MessageID   string `json:"messageId"`
		MessageText string `json:"messageText"`
		Reason      string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يرجى كتابة سبب الإبلاغ"})
		return
	}
	runes := []rune(reason)
	if len(runes) > 150 {
		reason = string(runes[:150])
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	reporter := findUserLocked(strings.TrimSpace(req.ReporterID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	if reporter == nil || target == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}

	repID, _ := generateID("rep_")
	rep := PlayerReport{
		ID:           repID,
		TargetID:     target.ID,
		TargetName:   target.Username,
		ReporterID:   reporter.ID,
		ReporterName: reporter.Username,
		MessageID:    req.MessageID,
		MessageText:  req.MessageText,
		Reason:       reason,
		Timestamp:    time.Now().UTC().Format("2006-01-02 15:04"),
	}
	store.Reports = append(store.Reports, rep)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "report": rep})
}

// ============ التجسس، الهجوم، الحشد، والتحركات العالمية ============
func handleSpyStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		AttackerID string `json:"attackerId"`
		TargetID   string `json:"targetId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	att := findUserLocked(strings.TrimSpace(req.AttackerID), "")
	tgt := findUserLocked(strings.TrimSpace(req.TargetID), "")
	if att == nil || tgt == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الهدف غير موجود"})
		return
	}
	if att.ID == tgt.ID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا يمكنك التجسس على قاعدتك"})
		return
	}

	nowMs := time.Now().UnixMilli()
	for _, cs := range store.CapturedSpies {
		if !cs.Released && cs.AttackerID == att.ID && nowMs < cs.ReleaseAt {
			remHours := math.Ceil(float64(cs.ReleaseAt-nowMs) / 3600000.0)
			writeJSON(w, http.StatusForbidden, map[string]any{
				"ok":    false,
				"error": fmt.Sprintf("جاسوسك أسير لدى القائد (%s)! لا يمكنك التجسس لمدة %.0f ساعة (أو حررّه بدفع الفدية أو الانتصار في الحرب)", cs.TargetName, remHours),
			})
			return
		}
	}

	isIntel, _, _ := isUserIntelLocked(att)
	durMs := int64(SpyDurationMs)
	if isIntel {
		durMs = int64(float64(durMs) * 0.60) // امتياز سرعة تجسس للمخبر
	}
	if att.State.PersonalTechs.IntelLevel > 0 {
		durMs = int64(float64(durMs) * math.Max(0.55, 1.0-float64(att.State.PersonalTechs.IntelLevel)*0.03))
	}
	if durMs < 4000 {
		durMs = 4000
	}

	// استشعار ذكي لحظي إذا كان الهدف مخبراً معتمداً
	if tgtIntel, _, _ := isUserIntelLocked(tgt); tgtIntel {
		alertMsg := fmt.Sprintf("📡 استشعار ذكي لحظي: تم رصد محاولة تجسس قادمة نحوك الآن من القائد (%s)!", att.Username)
		addInteractiveMailToUserLocked(tgt, "system", "", "📡 إنذار استشعار استخباراتي لحظي", "نظام الاستشعار الذكي", alertMsg, "<p style='color:#fbbf24'>"+alertMsg+"</p>", MailActionButton{Enabled: false}, "intel_alert", "", "")
	}

	spyID, _ := generateID("spy_")
	mission := SpyMission{
		ID:           spyID,
		AttackerID:   att.ID,
		AttackerName: att.Username,
		TargetID:     tgt.ID,
		TargetName:   tgt.Username,
		IsIntelAgent: isIntel,
		StartTime:    nowMs,
		CompleteAt:   nowMs + durMs,
		Completed:    false,
	}
	store.SpyMissions = append(store.SpyMissions, mission)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "mission": mission})
}

func handleAttackStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		AttackerID string `json:"attackerId"`
		TargetID   string `json:"targetId"`
		ShipCount  int    `json:"shipCount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	att := findUserLocked(strings.TrimSpace(req.AttackerID), "")
	tgt := findUserLocked(strings.TrimSpace(req.TargetID), "")
	if att == nil || tgt == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الهدف غير موجود"})
		return
	}
	if req.ShipCount <= 0 || req.ShipCount > att.State.ShipCount {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "عدد السفن غير متاح في أسطولك"})
		return
	}

	techs := getAllianceTechsForUserLocked(att)
	costDiscount := float64(techs.BattleCost) * 0.06
	if costDiscount > 0.45 {
		costDiscount = 0.45
	}
	pearlCost := int(math.Max(1, math.Round(float64(req.ShipCount*PearlPerShip)*(1.0-costDiscount))))
	fuelCost := math.Max(1, math.Round(float64(req.ShipCount*FuelPerShip)*(1.0-costDiscount)))

	if att.State.Pearls < pearlCost || att.State.Fuel < fuelCost {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا تملك ما يكفي من اللؤلؤ البحري أو النفط"})
		return
	}

	att.State.Pearls -= pearlCost
	att.State.Fuel -= fuelCost
	att.State.ShipCount -= req.ShipCount

	soloSpeedMult := 1.0 + 0.10*float64(techs.SoloSpeed)
	if isUserGeneralLocked(att) {
		soloSpeedMult += 0.06
	}
	if isIntel, _, _ := isUserIntelLocked(att); isIntel {
		soloSpeedMult *= 0.80
	}
	nowMs := time.Now().UnixMilli()
	dist := math.Hypot(float64(tgt.State.BaseX-att.State.BaseX), float64(tgt.State.BaseY-att.State.BaseY))
	travelMs := int64(math.Max(4000, (dist/(MarchSpeedUnitsPerSec*soloSpeedMult))*1000.0))

	if tgtIntel, _, _ := isUserIntelLocked(tgt); tgtIntel {
		alertMsg := fmt.Sprintf("📡 استشعار ذكي لحظي: أسطول معادٍ (%d سفينة) بقيادة (%s) انطلق نحو قاعدتك الآن!", req.ShipCount, att.Username)
		addInteractiveMailToUserLocked(tgt, "wars", "lose", "🚨 إنذار هجوم لحظي (استشعار المخبر)", "نظام الاستشعار الذكي", alertMsg, "<p style='color:#fca5a5'>"+alertMsg+"</p>", MailActionButton{Enabled: false}, "intel_alert", "", "")
	}

	mrcID, _ := generateID("mrc_")
	march := March{
		ID:             mrcID,
		Kind:           "solo_attack",
		OwnerID:        att.ID,
		OwnerName:      att.Username,
		AllianceID:     att.State.AllianceID,
		AllianceTag:    att.State.AllianceTag,
		FromX:          float64(att.State.BaseX),
		FromY:          float64(att.State.BaseY),
		ToX:            float64(tgt.State.BaseX),
		ToY:            float64(tgt.State.BaseY),
		TargetUserID:   tgt.ID,
		TargetUsername: tgt.Username,
		ShipCount:      req.ShipCount,
		Contributors: []MarchContribution{{
			UserID:      att.ID,
			Username:    att.Username,
			AllianceTag: att.State.AllianceTag,
			ShipCount:   req.ShipCount,
			FromX:       att.State.BaseX,
			FromY:       att.State.BaseY,
		}},
		StartTime:  nowMs,
		ArriveTime: nowMs + travelMs,
		Status:     "moving",
	}
	store.Marches = append(store.Marches, march)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "march": march, "pearls": att.State.Pearls, "fuel": att.State.Fuel, "shipCount": att.State.ShipCount,
	})
}

func handleRallyCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		LeaderID    string `json:"leaderId"`
		TargetID    string `json:"targetId"`
		ShipCount   int    `json:"shipCount"`
		DurationMin int    `json:"durationMin"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	if req.DurationMin != 10 && req.DurationMin != 15 && req.DurationMin != 20 {
		req.DurationMin = 10
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	leader := findUserLocked(strings.TrimSpace(req.LeaderID), "")
	tgt := findUserLocked(strings.TrimSpace(req.TargetID), "")
	if leader == nil || tgt == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "القائد أو الهدف غير موجود"})
		return
	}
	if leader.State.AllianceID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يجب أن تكون منضماً لحلف لبدء حشد"})
		return
	}
	if req.ShipCount <= 0 || req.ShipCount > leader.State.ShipCount {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "عدد السفن غير متاح في أسطولك"})
		return
	}

	techs := getAllianceTechsForUserLocked(leader)
	costDiscount := float64(techs.BattleCost) * 0.06
	if costDiscount > 0.45 {
		costDiscount = 0.45
	}
	pearlCost := int(math.Max(1, math.Round(float64(req.ShipCount*PearlPerShip)*(1.0-costDiscount))))
	fuelCost := math.Max(1, math.Round(float64(req.ShipCount*FuelPerShip)*(1.0-costDiscount)))

	if leader.State.Pearls < pearlCost || leader.State.Fuel < fuelCost {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا تملك ما يكفي من اللؤلؤ البحري أو النفط"})
		return
	}

	leader.State.Pearls -= pearlCost
	leader.State.Fuel -= fuelCost
	leader.State.ShipCount -= req.ShipCount

	nowMs := time.Now().UnixMilli()
	rallyID, _ := generateID("rly_")
	rally := Rally{
		ID:          rallyID,
		AllianceID:  leader.State.AllianceID,
		LeaderID:    leader.ID,
		LeaderName:  leader.Username,
		LeaderTag:   leader.State.AllianceTag,
		BaseX:       leader.State.BaseX,
		BaseY:       leader.State.BaseY,
		TargetID:    tgt.ID,
		TargetName:  tgt.Username,
		TargetX:     tgt.State.BaseX,
		TargetY:     tgt.State.BaseY,
		DurationMin: req.DurationMin,
		CreatedAt:   nowMs,
		LaunchAt:    nowMs + int64(req.DurationMin)*60*1000,
		Launched:    false,
		Participants: []RallyParticipant{{
			UserID:      leader.ID,
			Username:    leader.Username,
			AllianceTag: leader.State.AllianceTag,
			ShipCount:   req.ShipCount,
			Status:      "arrived",
			ArriveAt:    0,
			FromX:       leader.State.BaseX,
			FromY:       leader.State.BaseY,
		}},
	}
	store.Rallies = append(store.Rallies, rally)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true, "rally": rally, "pearls": leader.State.Pearls, "fuel": leader.State.Fuel, "shipCount": leader.State.ShipCount,
	})
}

func handleRallyJoin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID    string `json:"userId"`
		RallyID   string `json:"rallyId"`
		ShipCount int    `json:"shipCount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	if req.ShipCount <= 0 || req.ShipCount > u.State.ShipCount {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "عدد السفن غير متاح"})
		return
	}

	var rally *Rally
	for i := range store.Rallies {
		if store.Rallies[i].ID == strings.TrimSpace(req.RallyID) && !store.Rallies[i].Launched {
			rally = &store.Rallies[i]
			break
		}
	}
	if rally == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحشد غير موجود أو انطلق بالفعل"})
		return
	}
	if u.State.AllianceID != rally.AllianceID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "هذا الحشد يخص حلفاً آخر"})
		return
	}

	techs := getAllianceTechsForUserLocked(u)
	costDiscount := float64(techs.BattleCost) * 0.06
	if costDiscount > 0.45 {
		costDiscount = 0.45
	}
	pearlCost := int(math.Max(1, math.Round(float64(req.ShipCount*PearlPerShip)*(1.0-costDiscount))))
	fuelCost := math.Max(1, math.Round(float64(req.ShipCount*FuelPerShip)*(1.0-costDiscount)))

	if u.State.Pearls < pearlCost || u.State.Fuel < fuelCost {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا تملك ما يكفي من اللؤلؤ البحري أو النفط"})
		return
	}

	u.State.Pearls -= pearlCost
	u.State.Fuel -= fuelCost
	u.State.ShipCount -= req.ShipCount

	rallySpeedMult := 1.0 + 0.10*float64(techs.RallySpeed)
	if isUserGeneralLocked(u) {
		rallySpeedMult += 0.06
	}
	if isIntel, _, _ := isUserIntelLocked(u); isIntel {
		rallySpeedMult *= 0.80
	}
	nowMs := time.Now().UnixMilli()
	dist := math.Hypot(float64(rally.BaseX-u.State.BaseX), float64(rally.BaseY-u.State.BaseY))
	travelMs := int64(math.Max(3000, (dist/(MarchSpeedUnitsPerSec*rallySpeedMult))*1000.0))
	arriveAt := nowMs + travelMs

	rally.Participants = append(rally.Participants, RallyParticipant{
		UserID:      u.ID,
		Username:    u.Username,
		AllianceTag: u.State.AllianceTag,
		ShipCount:   req.ShipCount,
		Status:      "en_route",
		ArriveAt:    arriveAt,
		FromX:       u.State.BaseX,
		FromY:       u.State.BaseY,
	})

	mrcID, _ := generateID("mrc_")
	store.Marches = append(store.Marches, March{
		ID:             mrcID,
		Kind:           "rally_join",
		OwnerID:        u.ID,
		OwnerName:      u.Username,
		AllianceID:     u.State.AllianceID,
		AllianceTag:    u.State.AllianceTag,
		RallyID:        rally.ID,
		FromX:          float64(u.State.BaseX),
		FromY:          float64(u.State.BaseY),
		ToX:            float64(rally.BaseX),
		ToY:            float64(rally.BaseY),
		TargetUserID:   rally.LeaderID,
		TargetUsername: rally.LeaderName,
		ShipCount:      req.ShipCount,
		StartTime:      nowMs,
		ArriveTime:     arriveAt,
		Status:         "moving",
	})

	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "rally": rally, "pearls": u.State.Pearls, "fuel": u.State.Fuel, "shipCount": u.State.ShipCount,
	})
}

func handleWorldState(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	allianceID := strings.TrimSpace(r.URL.Query().Get("allianceId"))
	userID := strings.TrimSpace(r.URL.Query().Get("userId"))

	store.mu.RLock()
	defer store.mu.RUnlock()

	activeMarches := make([]March, 0)
	allyUnderAttack := false
	for _, m := range store.Marches {
		if m.Status == "moving" {
			activeMarches = append(activeMarches, m)
			if allianceID != "" && (m.Kind == "solo_attack" || m.Kind == "rally_attack") && m.AllianceID != allianceID {
				if tgt := findUserLocked(m.TargetUserID, ""); tgt != nil && tgt.State.AllianceID == allianceID {
					allyUnderAttack = true
				}
			}
		}
	}

	activeRallies := make([]Rally, 0)
	allyDefenseRallies := make([]Rally, 0)
	for _, rl := range store.Rallies {
		if rl.Launched {
			continue
		}
		if allianceID != "" && rl.AllianceID == allianceID {
			activeRallies = append(activeRallies, rl)
		}
		if allianceID != "" && rl.AllianceID != allianceID {
			if tgt := findUserLocked(rl.TargetID, ""); tgt != nil && tgt.State.AllianceID == allianceID {
				allyDefenseRallies = append(allyDefenseRallies, rl)
			}
		}
	}

	activeSpies := make([]SpyMission, 0)
	if userID != "" {
		for _, sp := range store.SpyMissions {
			if sp.AttackerID == userID && !sp.Completed {
				activeSpies = append(activeSpies, sp)
			}
		}
	}

	pendingInvites := make([]AllianceInvite, 0)
	if userID != "" {
		if u := findUserLocked(userID, ""); u != nil && u.State.AllianceID == "" {
			for _, inv := range store.AllianceInvites {
				if inv.TargetID == userID {
					pendingInvites = append(pendingInvites, inv)
				}
			}
		}
	}

	myIsIntel := false
	myIsGeneral := false
	intelSensorAlerts := make([]map[string]any, 0)
	pendingSpyOrdersCount := 0
	if userID != "" {
		if u := findUserLocked(userID, ""); u != nil {
			myIsIntel, _, _ = isUserIntelLocked(u)
			myIsGeneral = isUserGeneralLocked(u)
			if myIsIntel {
				for _, m := range store.Marches {
					if m.Status == "moving" && m.TargetUserID == userID && (m.Kind == "solo_attack" || m.Kind == "rally_attack") {
						intelSensorAlerts = append(intelSensorAlerts, map[string]any{
							"attackerName": m.OwnerName,
							"shipCount":    m.ShipCount,
							"arriveTime":   m.ArriveTime,
						})
					}
				}
				for _, ord := range store.SpyOrders {
					if ord.InformantID == userID && ord.Status == "pending" {
						pendingSpyOrdersCount++
					}
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                    true,
		"marches":               activeMarches,
		"rallies":               activeRallies,
		"allyDefenseRallies":    allyDefenseRallies,
		"allyUnderAttack":       allyUnderAttack,
		"pendingInvites":        pendingInvites,
		"spies":                 activeSpies,
		"battles":               store.Battles,
		"myIsIntel":             myIsIntel,
		"myIsGeneral":           myIsGeneral,
		"intelSensorAlerts":     intelSensorAlerts,
		"pendingSpyOrdersCount": pendingSpyOrdersCount,
	})
}

// ============ لوحة الإدارة ============
func handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	store.mu.RLock()
	defer store.mu.RUnlock()

	list := make([]AdminUserSummary, 0, len(store.Users))
	for _, u := range store.Users {
		userReports := make([]PlayerReport, 0)
		for _, rep := range store.Reports {
			if rep.TargetID == u.ID {
				userReports = append(userReports, rep)
			}
		}
		list = append(list, AdminUserSummary{
			ID:          u.ID,
			Username:    u.Username,
			CreatedAt:   u.CreatedAt,
			LastLogin:   u.LastLogin,
			Level:       u.State.Level,
			BaseX:       u.State.BaseX,
			BaseY:       u.State.BaseY,
			Banned:      u.State.Banned,
			BanReason:   u.State.BanReason,
			MailCount:   len(u.State.SystemMail),
			ReportCount: len(userReports),
			Reports:     userReports,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "users": list})
}

type banRequest struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Banned   bool   `json:"banned"`
	Reason   string `json:"reason"`
}

func handleAdminBan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req banRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.ID), strings.TrimSpace(req.Username))
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}

	u.State.Banned = req.Banned
	if req.Banned {
		reason := strings.TrimSpace(req.Reason)
		if reason == "" {
			reason = "مخالفة قوانين القيادة"
		}
		u.State.BanReason = reason
	} else {
		u.State.BanReason = ""
	}

	if err := saveStoreLocked(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر حفظ حالة الحظر"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "id": u.ID, "username": u.Username,
		"banned": u.State.Banned, "banReason": u.State.BanReason,
	})
}

type sendSystemMailRequest struct {
	ID        string           `json:"id"`
	Username  string           `json:"username"`
	Title     string           `json:"title"`
	BodyHTML  string           `json:"bodyHtml"`
	BodyPlain string           `json:"bodyPlain"`
	ActionBtn MailActionButton `json:"actionBtn"`
}

func handleAdminSendMail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req sendSystemMailRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	title := strings.TrimSpace(req.Title)
	bodyHTML := strings.TrimSpace(req.BodyHTML)
	bodyPlain := strings.TrimSpace(req.BodyPlain)
	if title == "" || (bodyHTML == "" && bodyPlain == "") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يرجى إدخال عنوان الرسالة ونصها"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.ID), strings.TrimSpace(req.Username))
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}

	mailID, err := generateID("sys_")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر توليد معرف الرسالة"})
		return
	}

	btn := req.ActionBtn
	if btn.Enabled {
		if strings.TrimSpace(btn.Label) == "" {
			btn.Label = "ادخل للموقع الآن"
		}
		if strings.TrimSpace(btn.URL) == "" {
			btn.URL = "game.html"
		}
		if strings.TrimSpace(btn.Color) == "" {
			btn.Color = "blue"
		}
	}

	item := SystemMailItem{
		ID:        mailID,
		Category:  "system",
		Title:     title,
		Sender:    "النظام الإداري",
		Time:      time.Now().UTC().Format("2006-01-02 15:04"),
		Coords:    fmt.Sprintf("X: %d | Y: %d", u.State.BaseX, u.State.BaseY),
		Unread:    true,
		Fav:       false,
		BodyHTML:  bodyHTML,
		BodyPlain: bodyPlain,
		ActionBtn: btn,
	}

	if u.State.SystemMail == nil {
		u.State.SystemMail = []SystemMailItem{}
	}
	u.State.SystemMail = append([]SystemMailItem{item}, u.State.SystemMail...)
	recalculateUnreadLocked(u)

	if err := saveStoreLocked(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر حفظ رسالة النظام"})
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"ok": true, "mail": item, "mailUnread": u.State.MailUnread,
	})
}

func handleSystemMailGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	username := strings.TrimSpace(r.URL.Query().Get("username"))

	store.mu.RLock()
	defer store.mu.RUnlock()

	u := findUserLocked(id, username)
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	mails := u.State.SystemMail
	if mails == nil {
		mails = []SystemMailItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "mails": mails, "mailUnread": u.State.MailUnread,
	})
}

type mailUpdateRequest struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	MailID   string `json:"mailId"`
	Action   string `json:"action"`
}

func handleSystemMailUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req mailUpdateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.ID), strings.TrimSpace(req.Username))
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}

	switch req.Action {
	case "mark_all_read":
		for i := range u.State.SystemMail {
			u.State.SystemMail[i].Unread = false
		}
	case "read":
		for i := range u.State.SystemMail {
			if u.State.SystemMail[i].ID == req.MailID {
				u.State.SystemMail[i].Unread = false
			}
		}
	case "fav":
		for i := range u.State.SystemMail {
			if u.State.SystemMail[i].ID == req.MailID {
				u.State.SystemMail[i].Fav = !u.State.SystemMail[i].Fav
			}
		}
	case "delete":
		filtered := make([]SystemMailItem, 0, len(u.State.SystemMail))
		for _, m := range u.State.SystemMail {
			if m.ID != req.MailID {
				filtered = append(filtered, m)
			}
		}
		u.State.SystemMail = filtered
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "إجراء غير معروف"})
		return
	}

	recalculateUnreadLocked(u)
	if err := saveStoreLocked(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر تحديث البريد"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "mails": u.State.SystemMail, "mailUnread": u.State.MailUnread,
	})
}


// ============ نظام المخابرات السرية، الفدية، والتقنيات الشخصية ============

func handleIntelAssign(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ActorID  string `json:"actorId"`
		TargetID string `json:"targetId"`
		Assign   bool   `json:"assign"`
		IsChief  bool   `json:"isChief"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	actor := findUserLocked(strings.TrimSpace(req.ActorID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(actor)
	if actor == nil || target == nil || al == nil || target.State.AllianceID != al.ID {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "العضو أو الحلف غير موجود"})
		return
	}
	if al.LeaderID != actor.ID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط قائد الحلف يملك صلاحية تعيين الجهاز الاستخباراتي السري"})
		return
	}
	if target.ID == al.LeaderID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "القائد لا يعين نفسه كمخبر"})
		return
	}
	if al.IntelAgents == nil {
		al.IntelAgents = map[string]IntelAgentRecord{}
	}

	if req.Assign {
		if getMemberRoleLocked(al, target.ID) == RoleGeneral {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "لا يمكن تعيين الجنرال كمخبر معتمد في نفس الوقت!"})
			return
		}
		_, already := al.IntelAgents[target.ID]
		if !already && len(al.IntelAgents) >= MaxIntelAgents {
			writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "وصل الحلف للحد الأقصى (4 مناصب مخبر معتمد)"})
			return
		}
		nowMs := time.Now().UnixMilli()
		if req.IsChief {
			for k, v := range al.IntelAgents {
				v.IsChief = false
				al.IntelAgents[k] = v
			}
		}
		isChief := req.IsChief || len(al.IntelAgents) == 0
		if already {
			rec := al.IntelAgents[target.ID]
			if req.IsChief {
				rec.IsChief = true
			}
			al.IntelAgents[target.ID] = rec
		} else {
			al.IntelAgents[target.ID] = IntelAgentRecord{
				UserID:       target.ID,
				AssignedAt:   nowMs,
				LastSalaryAt: nowMs,
				IsChief:      isChief,
			}
			msg := fmt.Sprintf("🕵️ تعيين سري للغاية: منحك قائد الحلف (%s) رتبة 'الجهاز الاستخباراتي المعتمد'. هويتك سرية تماماً ولا يراها أي عضو في الحلف! راتبك الدوري كل 12 ساعة يبدأ من 1,680 لؤلؤة ويزيد بتطوير تقنيات قاعدتك الشخصية.", actor.Username)
			addMailToUserLocked(target, "system", "win", "🕵️ تكليف سري: الجهاز الاستخباراتي المعتمد", "قائد الحلف", msg, "<p>"+msg+"</p>")
		}
	} else {
		delete(al.IntelAgents, target.ID)
	}

	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "intelCount": len(al.IntelAgents)})
}

func handleIntelBonus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ActorID  string `json:"actorId"`
		TargetID string `json:"targetId"`
		Pearls   int    `json:"pearls"`
		Fuel     int    `json:"fuel"`
		Ships    int    `json:"ships"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	if req.Pearls < 0 || req.Fuel < 0 || req.Ships < 0 || (req.Pearls == 0 && req.Fuel == 0 && req.Ships == 0) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "أدخل كمية صالحة للمكافأة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	actor := findUserLocked(strings.TrimSpace(req.ActorID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(actor)
	if actor == nil || target == nil || al == nil || al.LeaderID != actor.ID || target.State.AllianceID != al.ID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "صلاحية غير متاحة"})
		return
	}
	if actor.State.Pearls < req.Pearls || actor.State.Fuel < float64(req.Fuel) || actor.State.ShipCount < req.Ships {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "مواردك أو سفنك لا تكفي لمنح هذه المكافأة"})
		return
	}

	actor.State.Pearls -= req.Pearls
	actor.State.Fuel -= float64(req.Fuel)
	actor.State.ShipCount -= req.Ships

	target.State.Pearls += req.Pearls
	target.State.Fuel += float64(req.Fuel)
	target.State.ShipCount += req.Ships

	msg := fmt.Sprintf("🎁 مكافأة سرية من قائد الحلف (%s): +%d لؤلؤة، +%d نفط، +%d سفينة حربية تقديراً لجهودك الاستخباراتية!", actor.Username, req.Pearls, req.Fuel, req.Ships)
	addMailToUserLocked(target, "resources", "win", "🎁 مكافأة خاصة من القائد", "قائد الحلف", msg, "<p>"+msg+"</p>")

	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "leaderPearls": actor.State.Pearls, "leaderFuel": actor.State.Fuel, "leaderShips": actor.State.ShipCount})
}

func handleSpyOrderSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		LeaderID    string `json:"leaderId"`
		InformantID string `json:"informantId"`
		TargetID    string `json:"targetId"`
		Note        string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	leader := findUserLocked(strings.TrimSpace(req.LeaderID), "")
	inf := findUserLocked(strings.TrimSpace(req.InformantID), "")
	tgt := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(leader)
	if leader == nil || inf == nil || tgt == nil || al == nil || al.LeaderID != leader.ID {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "بيانات القائد أو المخبر أو الهدف غير صحيحة"})
		return
	}
	if _, ok := al.IntelAgents[inf.ID]; !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "هذا العضو ليس ضمن الجهاز الاستخباراتي المعتمد"})
		return
	}

	dist, fuelCost, pearlCost, commission := calcSpyMissionCost(inf, tgt)
	ordID, _ := generateID("ord_")
	ord := SpyOrder{
		ID:            ordID,
		AllianceID:    al.ID,
		LeaderID:      leader.ID,
		LeaderName:    leader.Username,
		InformantID:   inf.ID,
		InformantName: inf.Username,
		TargetID:      tgt.ID,
		TargetName:    tgt.Username,
		Note:          strings.TrimSpace(req.Note),
		Distance:      math.Round(dist),
		FuelCost:      fuelCost,
		PearlCost:     pearlCost,
		Commission:    commission,
		Status:        "pending",
		CreatedAt:     time.Now().UnixMilli(),
	}
	store.SpyOrders = append(store.SpyOrders, ord)

	msg := fmt.Sprintf("🕵️ أمر تجسس سري من قائد الحلف (%s): المطلوب التجسس على القاعدة (%s) [المسافة: %.0f km]. عمولتك عند التنفيذ: +%d لؤلؤة. افتح صفحة الأعضاء أو البريد للقبول أو الرفض.", leader.Username, tgt.Username, dist, commission)
	addInteractiveMailToUserLocked(inf, "system", "", "📩 أمر استخباراتي سري جديد", "قائد الحلف", msg, "<p>"+msg+"</p>", MailActionButton{Enabled: false}, "intel_order", "", ordID)

	_ = saveStoreLocked()
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "order": ord})
}

func handleSpyOrderRespond(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		InformantID string `json:"informantId"`
		OrderID     string `json:"orderId"`
		Action      string `json:"action"` // "accept" | "reject"
		Reason      string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	var ord *SpyOrder
	for i := range store.SpyOrders {
		if store.SpyOrders[i].ID == strings.TrimSpace(req.OrderID) {
			ord = &store.SpyOrders[i]
			break
		}
	}
	if ord == nil || ord.Status != "pending" {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الأمر غير موجود أو تم الرد عليه مسبقاً"})
		return
	}
	if ord.InformantID != strings.TrimSpace(req.InformantID) {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "هذا الأمر غير موجه لك"})
		return
	}

	inf := findUserLocked(ord.InformantID, "")
	leader := findUserLocked(ord.LeaderID, "")
	tgt := findUserLocked(ord.TargetID, "")
	if inf == nil || leader == nil || tgt == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "تعذر العثور على الأطراف"})
		return
	}

	nowMs := time.Now().UnixMilli()
	if req.Action == "reject" {
		ord.Status = "rejected"
		ord.RejectReason = strings.TrimSpace(req.Reason)
		ord.RespondedAt = nowMs
		lMsg := fmt.Sprintf("❌ رفض المخبر (%s) أمر التجسس على (%s). السبب: %s", inf.Username, tgt.Username, ord.RejectReason)
		addMailToUserLocked(leader, "system", "lose", "رفض أمر استخباراتي", "الجهاز الاستخباراتي", lMsg, "<p>"+lMsg+"</p>")
		_ = saveStoreLocked()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "rejected"})
		return
	}

	for _, cs := range store.CapturedSpies {
		if !cs.Released && cs.AttackerID == inf.ID && nowMs < cs.ReleaseAt {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "جاسوسك أسير حالياً ولا يمكنك تنفيذ المهمة!"})
			return
		}
	}

	totalPearls := ord.PearlCost + ord.Commission
	if leader.State.Pearls < totalPearls || leader.State.Fuel < float64(ord.FuelCost) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": fmt.Sprintf("موارد القائد لا تكفي لتغطية المهمة (%d لؤلؤة و %d نفط)", totalPearls, ord.FuelCost)})
		return
	}

	leader.State.Pearls -= totalPearls
	leader.State.Fuel -= float64(ord.FuelCost)
	inf.State.Pearls += ord.Commission

	ord.Status = "accepted"
	ord.RespondedAt = nowMs

	durMs := int64(float64(SpyDurationMs) * 0.60)
	if inf.State.PersonalTechs.IntelLevel > 0 {
		durMs = int64(float64(durMs) * math.Max(0.55, 1.0-float64(inf.State.PersonalTechs.IntelLevel)*0.03))
	}
	if durMs < 4000 {
		durMs = 4000
	}

	if tgtIntel, _, _ := isUserIntelLocked(tgt); tgtIntel {
		alertMsg := fmt.Sprintf("📡 استشعار ذكي لحظي: رصدت أجهزة الاستشعار تسللاً استخباراتياً قادماً نحو قاعدتك!")
		addInteractiveMailToUserLocked(tgt, "system", "", "📡 إنذار استشعار لحظي", "نظام الاستشعار الذكي", alertMsg, "<p>"+alertMsg+"</p>", MailActionButton{Enabled: false}, "intel_alert", "", "")
	}

	spyID, _ := generateID("spy_")
	store.SpyMissions = append(store.SpyMissions, SpyMission{
		ID:           spyID,
		AttackerID:   inf.ID,
		AttackerName: inf.Username,
		TargetID:     tgt.ID,
		TargetName:   tgt.Username,
		ReportToID:   leader.ID,
		IsIntelAgent: true,
		StartTime:    nowMs,
		CompleteAt:   nowMs + durMs,
		Completed:    false,
	})

	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "status": "accepted", "commission": ord.Commission})
}

func handleIntelRallyCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ActorID  string `json:"actorId"`
		TargetID string `json:"targetId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	actor := findUserLocked(strings.TrimSpace(req.ActorID), "")
	tgt := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(actor)
	if actor == nil || tgt == nil || al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحلف أو الهدف غير موجود"})
		return
	}
	_, isActorIntel := al.IntelAgents[actor.ID]
	if al.LeaderID != actor.ID && !isActorIntel {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "مقتصر على القائد أو أعضاء الجهاز الاستخباراتي"})
		return
	}
	if len(al.IntelAgents) < 2 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يتطلب الحشد الاستخباراتي السري وجود مخبرين اثنين على الأقل (2/4 أو 3/4 أو 4/4)"})
		return
	}

	// تجميع كل المخبرين في الحشد السري نحو قاعدة رئيس الاستخبارات (أو القائد)
	chiefUser := actor
	partIDs := make([]string, 0, len(al.IntelAgents))
	partNames := make([]string, 0, len(al.IntelAgents))
	for uid, rec := range al.IntelAgents {
		if u := findUserLocked(uid, ""); u != nil {
			partIDs = append(partIDs, u.ID)
			partNames = append(partNames, u.Username)
			if rec.IsChief {
				chiefUser = u
			}
		}
	}

	nowMs := time.Now().UnixMilli()
	irID, _ := generateID("irly_")
	ir := IntelRally{
		ID:               irID,
		AllianceID:       al.ID,
		InitiatorID:      actor.ID,
		InitiatorName:    actor.Username,
		ChiefBaseX:       chiefUser.State.BaseX,
		ChiefBaseY:       chiefUser.State.BaseY,
		TargetID:         tgt.ID,
		TargetName:       tgt.Username,
		TargetX:          tgt.State.BaseX,
		TargetY:          tgt.State.BaseY,
		ParticipantIDs:   partIDs,
		ParticipantNames: partNames,
		GatherAt:         nowMs + 4000,
		CompleteAt:       nowMs + 9000, // قافلة سرية سريعة لا ترى بالعين
		Completed:        false,
	}
	store.IntelRallies = append(store.IntelRallies, ir)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "intelRally": ir})
}

func handleSpyCaptureAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID       string `json:"userId"`
		CaptureID    string `json:"captureId"`
		Action       string `json:"action"` // "ransom" | "release" | "pay_ransom"
		RansomAmount int    `json:"ransomAmount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	var cs *CapturedSpy
	for i := range store.CapturedSpies {
		if store.CapturedSpies[i].ID == strings.TrimSpace(req.CaptureID) {
			cs = &store.CapturedSpies[i]
			break
		}
	}
	if cs == nil || cs.Released {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "السجل غير موجود أو تم إطلاق سراح الجاسوس بالفعل"})
		return
	}

	actor := findUserLocked(strings.TrimSpace(req.UserID), "")
	captor := findUserLocked(cs.TargetID, "")
	attacker := findUserLocked(cs.AttackerID, "")
	if actor == nil || captor == nil || attacker == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "أحد الأطراف غير موجود"})
		return
	}

	switch req.Action {
	case "release":
		if actor.ID != captor.ID {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط من أسر الجاسوس يمكنه إطلاق سراحه"})
			return
		}
		cs.Released = true
		msg := fmt.Sprintf("🕊️ قام القائد (%s) بإطلاق سراح جاسوسك الأسير! يمكنك الآن التجسس بحرية.", captor.Username)
		addMailToUserLocked(attacker, "system", "win", "🕊️ إطلاق سراح الجاسوس", captor.Username, msg, "<p>"+msg+"</p>")

	case "ransom":
		if actor.ID != captor.ID {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط من أسر الجاسوس يمكنه طلب فدية"})
			return
		}
		amt := req.RansomAmount
		if amt < 500 {
			amt = 5000
		}
		cs.RansomRequested = true
		cs.RansomAmount = amt
		msg := fmt.Sprintf("💰 طلب القائد (%s) فدية قدرها (%d لؤلؤة بحرية) لإطلاق سراح جاسوسك الأسير فوراً.", captor.Username, amt)
		addInteractiveMailToUserLocked(attacker, "system", "lose", "💰 مطالبة بفدية لتحرير الجاسوس", captor.Username, msg, "<p>"+msg+"</p>", MailActionButton{Enabled: false}, "ransom_demand", cs.ID, "")

	case "pay_ransom":
		if actor.ID != attacker.ID {
			writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط صاحب الجاسوس يدفع الفدية"})
			return
		}
		if !cs.RansomRequested || cs.RansomAmount <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لم يتم تحديد فدية لهذا الجاسوس"})
			return
		}
		if attacker.State.Pearls < cs.RansomAmount {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": fmt.Sprintf("تحتاج إلى %d لؤلؤة لدفع الفدية", cs.RansomAmount)})
			return
		}
		attacker.State.Pearls -= cs.RansomAmount
		captor.State.Pearls += cs.RansomAmount
		cs.RansomPaid = true
		cs.Released = true
		cMsg := fmt.Sprintf("💰 دفع القائد (%s) الفدية (%d لؤلؤة) وتم إطلاق سراح الجاسوس!", attacker.Username, cs.RansomAmount)
		aMsg := fmt.Sprintf("✅ دفعت الفدية (%d لؤلؤة) وتم تحرير جاسوسك بنجاح!", cs.RansomAmount)
		addMailToUserLocked(captor, "resources", "win", "💰 استلام فدية الجاسوس", "أمن القاعدة", cMsg, "<p>"+cMsg+"</p>")
		addMailToUserLocked(attacker, "system", "win", "✅ تحرير الجاسوس بالفدية", "جهاز الاستخبارات", aMsg, "<p>"+aMsg+"</p>")

	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "إجراء غير معروف"})
		return
	}

	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "capturedSpy": cs, "pearls": actor.State.Pearls})
}

func handlePersonalTechUpgrade(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID  string `json:"userId"`
		TechKey string `json:"techKey"` // "securityLevel" | "intelLevel" | "militaryLevel" | "economyLevel"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}

	var curLvl *int
	switch req.TechKey {
	case "securityLevel":
		curLvl = &u.State.PersonalTechs.SecurityLevel
	case "intelLevel":
		curLvl = &u.State.PersonalTechs.IntelLevel
	case "militaryLevel":
		curLvl = &u.State.PersonalTechs.MilitaryLevel
	case "economyLevel":
		curLvl = &u.State.PersonalTechs.EconomyLevel
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "تقنية غير معروفة"})
		return
	}

	if *curLvl >= MaxPersonalTechLevel {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "وصلت هذه التقنية إلى المستوى الأقصى (MAX 10)"})
		return
	}

	nextLvl := *curLvl + 1
	pearlCost := 900 * nextLvl
	fuelCost := float64(250 * nextLvl)
	if u.State.Pearls < pearlCost || u.State.Fuel < fuelCost {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": fmt.Sprintf("تحتاج إلى %d لؤلؤة و %.0f نفط للتطوير للمستوى %d", pearlCost, fuelCost, nextLvl)})
		return
	}

	u.State.Pearls -= pearlCost
	u.State.Fuel -= fuelCost
	*curLvl = nextLvl
	addXPLocked(u, 30*nextLvl)
	_ = saveStoreLocked()

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"personalTechs": u.State.PersonalTechs,
		"pearls":        u.State.Pearls,
		"fuel":          u.State.Fuel,
	})
}


// ============ منصة warch videos (الفيديوهات والشورتس والملفات والحلف العام) ============

func ensureUploadDirs() error {
	for _, dir := range []string{"uploads", "uploads/videos", "uploads/thumbs", "uploads/avatars"} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}
	return nil
}

func saveUploadedMultipartFile(file io.Reader, dir, prefix, origName, defaultExt string) (string, error) {
	ext := strings.ToLower(filepath.Ext(origName))
	if ext == "" || len(ext) > 8 {
		ext = defaultExt
	}
	id, err := generateID(prefix)
	if err != nil {
		return "", err
	}
	filename := id + ext
	fullPath := filepath.Join(dir, filename)
	dst, err := os.Create(fullPath)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	if _, err := io.Copy(dst, file); err != nil {
		return "", err
	}
	return "/" + filepath.ToSlash(fullPath), nil
}

func containsString(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

func removeString(slice []string, target string) []string {
	out := make([]string, 0, len(slice))
	for _, s := range slice {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}

func canViewVideoLocked(v VideoItem, viewerID string) bool {
	if v.Visibility == "" || v.Visibility == "public" {
		return true
	}
	if viewerID != "" && viewerID == v.AuthorID {
		return true
	}
	if v.Visibility == "followers" && viewerID != "" {
		author := findUserLocked(v.AuthorID, "")
		if author != nil && containsString(author.State.FollowerIDs, viewerID) {
			return true
		}
	}
	return false
}

func buildPublicVideoViewLocked(v VideoItem, viewerID string) map[string]any {
	author := findUserLocked(v.AuthorID, "")
	authorName := v.AuthorName
	authorAvatar := v.AuthorAvatar
	isFollowing := false
	followerCount := 0
	allianceID := ""
	allianceName := ""
	allianceTag := ""
	if author != nil {
		authorName = author.Username
		authorAvatar = author.State.AvatarURL
		followerCount = len(author.State.FollowerIDs)
		allianceID = author.State.AllianceID
		allianceName = author.State.AllianceName
		allianceTag = author.State.AllianceTag
		if viewerID != "" {
			isFollowing = containsString(author.State.FollowerIDs, viewerID)
		}
	}
	comments := make([]VideoComment, len(v.Comments))
	for i, c := range v.Comments {
		cu := findUserLocked(c.UserID, "")
		if cu != nil {
			c.Username = cu.Username
			c.AvatarURL = cu.State.AvatarURL
		}
		c.IsCreator = (c.UserID == v.AuthorID)
		comments[i] = c
	}
	return map[string]any{
		"id":            v.ID,
		"authorId":      v.AuthorID,
		"authorName":    authorName,
		"authorAvatar":  authorAvatar,
		"followerCount": followerCount,
		"isFollowing":   isFollowing,
		"allianceId":    allianceID,
		"allianceName":  allianceName,
		"allianceTag":   allianceTag,
		"title":         v.Title,
		"visibility":    v.Visibility,
		"durationSec":   v.DurationSec,
		"isShort":       v.IsShort,
		"thumbUrl":      v.ThumbURL,
		"originalUrl":   v.OriginalURL,
		"mediumUrl":     v.MediumURL,
		"lowUrl":        v.LowURL,
		"viewsCount":    len(v.ViewedBy),
		"likesCount":    len(v.LikedBy),
		"dislikesCount": len(v.DislikedBy),
		"userLiked":     viewerID != "" && containsString(v.LikedBy, viewerID),
		"userDisliked":  viewerID != "" && containsString(v.DislikedBy, viewerID),
		"commentsCount": len(comments),
		"comments":      comments,
		"createdAt":     v.CreatedAt,
		"dateStr":       v.DateStr,
	}
}

func handleVideoAcceptRules(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID string `json:"userId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}
	u.State.VideoRulesAccepted = true
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "videoRulesAccepted": true})
}

func handleUserProfileUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	_ = ensureUploadDirs()
	r.Body = http.MaxBytesReader(w, r.Body, 12<<20)
	if err := r.ParseMultipartForm(12 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "فشل قراءة البيانات أو حجم الصورة كبير"})
		return
	}
	userID := strings.TrimSpace(r.FormValue("userId"))
	newUsername := strings.TrimSpace(r.FormValue("username"))

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(userID, "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}

	if newUsername != "" && newUsername != u.Username {
		if len([]rune(newUsername)) < 2 || len([]rune(newUsername)) > 24 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "الاسم يجب أن يكون بين 2 و 24 حرفاً"})
			return
		}
		for _, other := range store.Users {
			if other.ID != u.ID && strings.EqualFold(other.Username, newUsername) {
				writeJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "اسم القائد مستخدم بالفعل"})
				return
			}
		}
		u.Username = newUsername
	}

	if file, header, err := r.FormFile("avatar"); err == nil {
		defer file.Close()
		avatarURL, err := saveUploadedMultipartFile(file, "uploads/avatars", "av_", header.Filename, ".png")
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر حفظ الصورة"})
			return
		}
		u.State.AvatarURL = avatarURL
	}

	for i := range store.Videos {
		if store.Videos[i].AuthorID == u.ID {
			store.Videos[i].AuthorName = u.Username
			store.Videos[i].AuthorAvatar = u.State.AvatarURL
		}
	}
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"username":  u.Username,
		"avatarUrl": u.State.AvatarURL,
		"user":      u,
	})
}

func handleVideoUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	if err := ensureUploadDirs(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "تعذر تجهيز مجلد الرفع"})
		return
	}

	// الحد الأقصى للملف الأصلي 150MB + هامش للنسخ المتوسطة والضعيفة
	r.Body = http.MaxBytesReader(w, r.Body, MaxVideoUploadBytes+(120<<20))
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "حجم الفيديو يتجاوز الحد المسموح (150MB كحد أقصى)"})
		return
	}

	authorID := strings.TrimSpace(r.FormValue("authorId"))
	title := strings.TrimSpace(r.FormValue("title"))
	visibility := strings.TrimSpace(r.FormValue("visibility"))
	durationSec, _ := strconv.ParseFloat(strings.TrimSpace(r.FormValue("durationSec")), 64)

	if title == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يرجى كتابة عنوان الفيديو"})
		return
	}
	if len([]rune(title)) > MaxVideoTitleRunes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "العنوان يتجاوز 155 حرفاً"})
		return
	}
	if visibility != "public" && visibility != "private" && visibility != "followers" {
		visibility = "public"
	}

	origFile, origHeader, err := r.FormFile("original")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يرجى اختيار ملف الفيديو"})
		return
	}
	defer origFile.Close()
	if origHeader.Size > MaxVideoUploadBytes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "حجم ملف الفيديو الأصلي يتعدى 150MB"})
		return
	}

	origURL, err := saveUploadedMultipartFile(origFile, "uploads/videos", "vid_orig_", origHeader.Filename, ".mp4")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "فشل حفظ النسخة الأصلية"})
		return
	}

	mediumURL := origURL
	if medFile, medHeader, err := r.FormFile("medium"); err == nil {
		defer medFile.Close()
		if u, err := saveUploadedMultipartFile(medFile, "uploads/videos", "vid_med_", medHeader.Filename, ".webm"); err == nil {
			mediumURL = u
		}
	}

	lowURL := mediumURL
	if lowFile, lowHeader, err := r.FormFile("low"); err == nil {
		defer lowFile.Close()
		if u, err := saveUploadedMultipartFile(lowFile, "uploads/videos", "vid_low_", lowHeader.Filename, ".webm"); err == nil {
			lowURL = u
		}
	}

	thumbURL := ""
	if thFile, thHeader, err := r.FormFile("thumbnail"); err == nil {
		defer thFile.Close()
		if u, err := saveUploadedMultipartFile(thFile, "uploads/thumbs", "th_", thHeader.Filename, ".jpg"); err == nil {
			thumbURL = u
		}
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(authorID, "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحساب غير موجود"})
		return
	}
	if u.State.Banned {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "هذا الحساب محظور"})
		return
	}

	vidID, _ := generateID("vid_")
	now := time.Now()
	item := VideoItem{
		ID:           vidID,
		AuthorID:     u.ID,
		AuthorName:   u.Username,
		AuthorAvatar: u.State.AvatarURL,
		Title:        title,
		Visibility:   visibility,
		DurationSec:  durationSec,
		IsShort:      durationSec > 0 && durationSec < ShortMaxDurationSec,
		ThumbURL:     thumbURL,
		OriginalURL:  origURL,
		MediumURL:    mediumURL,
		LowURL:       lowURL,
		ViewsCount:   0,
		ViewedBy:     []string{},
		LikedBy:      []string{},
		DislikedBy:   []string{},
		Comments:     []VideoComment{},
		CreatedAt:    now.UnixMilli(),
		DateStr:      now.Format("2006/01/02"),
	}
	store.Videos = append([]VideoItem{item}, store.Videos...)
	_ = saveStoreLocked()

	writeJSON(w, http.StatusCreated, map[string]any{
		"ok":    true,
		"video": buildPublicVideoViewLocked(item, u.ID),
	})
}

func handleVideoList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	viewerID := strings.TrimSpace(r.URL.Query().Get("viewerId"))
	filter := strings.TrimSpace(r.URL.Query().Get("filter")) // all | videos | shorts | following
	query := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
	authorID := strings.TrimSpace(r.URL.Query().Get("authorId"))

	store.mu.RLock()
	defer store.mu.RUnlock()

	viewer := findUserLocked(viewerID, "")
	followingSet := map[string]bool{}
	if viewer != nil {
		for _, fid := range viewer.State.FollowingIDs {
			followingSet[fid] = true
		}
	}

	out := make([]map[string]any, 0)
	for _, v := range store.Videos {
		if !canViewVideoLocked(v, viewerID) {
			continue
		}
		if authorID != "" && v.AuthorID != authorID {
			continue
		}
		if filter == "shorts" && !v.IsShort {
			continue
		}
		if filter == "videos" && v.IsShort {
			continue
		}
		if filter == "following" && !followingSet[v.AuthorID] {
			continue
		}
		if query != "" {
			if !strings.Contains(strings.ToLower(v.Title), query) && !strings.Contains(strings.ToLower(v.AuthorName), query) {
				continue
			}
		}
		out = append(out, buildPublicVideoViewLocked(v, viewerID))
	}

	var followingAccounts []map[string]any
	if viewer != nil {
		for _, fid := range viewer.State.FollowingIDs {
			fu := findUserLocked(fid, "")
			if fu != nil {
				followingAccounts = append(followingAccounts, map[string]any{
					"id":        fu.ID,
					"username":  fu.Username,
					"avatarUrl": fu.State.AvatarURL,
				})
			}
		}
	}
	if followingAccounts == nil {
		followingAccounts = []map[string]any{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"videos":            out,
		"followingAccounts": followingAccounts,
	})
}

func handleVideoGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	vidID := strings.TrimSpace(r.URL.Query().Get("id"))
	viewerID := strings.TrimSpace(r.URL.Query().Get("viewerId"))

	store.mu.RLock()
	defer store.mu.RUnlock()

	for _, v := range store.Videos {
		if v.ID == vidID {
			if !canViewVideoLocked(v, viewerID) {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "هذا الفيديو خاص"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":    true,
				"video": buildPublicVideoViewLocked(v, viewerID),
			})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الفيديو غير موجود"})
}

func handleVideoUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	_ = ensureUploadDirs()
	r.Body = http.MaxBytesReader(w, r.Body, 15<<20)
	if err := r.ParseMultipartForm(15 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة الطلب غير صحيحة"})
		return
	}
	vidID := strings.TrimSpace(r.FormValue("videoId"))
	userID := strings.TrimSpace(r.FormValue("userId"))
	title := strings.TrimSpace(r.FormValue("title"))
	visibility := strings.TrimSpace(r.FormValue("visibility"))

	store.mu.Lock()
	defer store.mu.Unlock()

	for i := range store.Videos {
		if store.Videos[i].ID == vidID {
			if store.Videos[i].AuthorID != userID {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "لا تملك صلاحية تعديل هذا الفيديو"})
				return
			}
			if title != "" {
				if len([]rune(title)) > MaxVideoTitleRunes {
					writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "العنوان يتجاوز 155 حرفاً"})
					return
				}
				store.Videos[i].Title = title
			}
			if visibility == "public" || visibility == "private" || visibility == "followers" {
				store.Videos[i].Visibility = visibility
			}
			if thFile, thHeader, err := r.FormFile("thumbnail"); err == nil {
				defer thFile.Close()
				if u, err := saveUploadedMultipartFile(thFile, "uploads/thumbs", "th_", thHeader.Filename, ".jpg"); err == nil {
					store.Videos[i].ThumbURL = u
				}
			}
			_ = saveStoreLocked()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "video": buildPublicVideoViewLocked(store.Videos[i], userID)})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الفيديو غير موجود"})
}

func handleVideoDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		VideoID string `json:"videoId"`
		UserID  string `json:"userId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	for i := range store.Videos {
		if store.Videos[i].ID == strings.TrimSpace(req.VideoID) {
			if store.Videos[i].AuthorID != strings.TrimSpace(req.UserID) {
				writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "لا تملك صلاحية حذف هذا الفيديو"})
				return
			}
			store.Videos = append(store.Videos[:i], store.Videos[i+1:]...)
			_ = saveStoreLocked()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الفيديو غير موجود"})
}

func handleVideoView(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		VideoID string `json:"videoId"`
		UserID  string `json:"userId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	uid := strings.TrimSpace(req.UserID)
	if uid == "" || uid == "guest" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "counted": false})
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	for i := range store.Videos {
		if store.Videos[i].ID == strings.TrimSpace(req.VideoID) {
			// تحتسب المشاهدة مرة واحدة فقط لكل حساب
			if !containsString(store.Videos[i].ViewedBy, uid) {
				store.Videos[i].ViewedBy = append(store.Videos[i].ViewedBy, uid)
				store.Videos[i].ViewsCount = len(store.Videos[i].ViewedBy)
				_ = saveStoreLocked()
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "viewsCount": len(store.Videos[i].ViewedBy)})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الفيديو غير موجود"})
}

func handleVideoReact(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		VideoID string `json:"videoId"`
		UserID  string `json:"userId"`
		Action  string `json:"action"` // "like" | "dislike"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	uid := strings.TrimSpace(req.UserID)
	if uid == "" || uid == "guest" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "يجب تسجيل الدخول أولاً"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	for i := range store.Videos {
		if store.Videos[i].ID == strings.TrimSpace(req.VideoID) {
			v := &store.Videos[i]
			if req.Action == "like" {
				if containsString(v.LikedBy, uid) {
					v.LikedBy = removeString(v.LikedBy, uid)
				} else {
					v.LikedBy = append(v.LikedBy, uid)
					v.DislikedBy = removeString(v.DislikedBy, uid)
				}
			} else if req.Action == "dislike" {
				if containsString(v.DislikedBy, uid) {
					v.DislikedBy = removeString(v.DislikedBy, uid)
				} else {
					v.DislikedBy = append(v.DislikedBy, uid)
					v.LikedBy = removeString(v.LikedBy, uid)
				}
			}
			_ = saveStoreLocked()
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":            true,
				"likesCount":    len(v.LikedBy),
				"dislikesCount": len(v.DislikedBy),
				"userLiked":     containsString(v.LikedBy, uid),
				"userDisliked":  containsString(v.DislikedBy, uid),
			})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الفيديو غير موجود"})
}

func handleVideoComment(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		VideoID  string `json:"videoId"`
		UserID   string `json:"userId"`
		Text     string `json:"text"`
		ParentID string `json:"parentId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يرجى كتابة تعليق"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "يجب تسجيل الدخول للتعليق"})
		return
	}

	for i := range store.Videos {
		if store.Videos[i].ID == strings.TrimSpace(req.VideoID) {
			v := &store.Videos[i]
			cID, _ := generateID("cmt_")
			now := time.Now()
			comment := VideoComment{
				ID:        cID,
				VideoID:   v.ID,
				UserID:    u.ID,
				Username:  u.Username,
				AvatarURL: u.State.AvatarURL,
				IsCreator: u.ID == v.AuthorID,
				Text:      text,
				ParentID:  strings.TrimSpace(req.ParentID),
				CreatedAt: now.UnixMilli(),
				TimeStr:   now.Format("2006/01/02 15:04"),
			}
			v.Comments = append(v.Comments, comment)

			// إرسال إشعار عند الرد على تعليق
			if comment.ParentID != "" {
				for _, pc := range v.Comments {
					if pc.ID == comment.ParentID && pc.UserID != u.ID {
						nID, _ := generateID("notif_")
						store.VideoNotifications = append([]VideoNotification{{
							ID:          nID,
							RecipientID: pc.UserID,
							ActorID:     u.ID,
							ActorName:   u.Username,
							ActorAvatar: u.State.AvatarURL,
							VideoID:     v.ID,
							VideoTitle:  v.Title,
							IsShort:     v.IsShort,
							CommentID:   comment.ID,
							ReplyText:   text,
							Read:        false,
							CreatedAt:   now.UnixMilli(),
							TimeStr:     now.Format("2006/01/02 15:04"),
						}}, store.VideoNotifications...)
						break
					}
				}
			}

			_ = saveStoreLocked()
			writeJSON(w, http.StatusCreated, map[string]any{
				"ok":       true,
				"comment":  comment,
				"comments": buildPublicVideoViewLocked(*v, u.ID)["comments"],
			})
			return
		}
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الفيديو غير موجود"})
}

func handleVideoReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		VideoID    string `json:"videoId"`
		ReporterID string `json:"reporterId"`
		Reason     string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يرجى كتابة سبب الإبلاغ"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	reporter := findUserLocked(strings.TrimSpace(req.ReporterID), "")
	if reporter == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "يجب تسجيل الدخول للإبلاغ"})
		return
	}

	var targetVid *VideoItem
	for i := range store.Videos {
		if store.Videos[i].ID == strings.TrimSpace(req.VideoID) {
			targetVid = &store.Videos[i]
			break
		}
	}
	if targetVid == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الفيديو غير موجود"})
		return
	}

	ts := time.Now().UTC().Format("2006-01-02 15:04")
	vrID, _ := generateID("vrep_")
	vrep := VideoReport{
		ID:           vrID,
		VideoID:      targetVid.ID,
		VideoTitle:   targetVid.Title,
		AuthorID:     targetVid.AuthorID,
		AuthorName:   targetVid.AuthorName,
		ReporterID:   reporter.ID,
		ReporterName: reporter.Username,
		Reason:       reason,
		Timestamp:    ts,
	}
	store.VideoReports = append([]VideoReport{vrep}, store.VideoReports...)

	// إرسال البلاغ أيضاً للوحة admin العامة
	repID, _ := generateID("rep_")
	store.Reports = append(store.Reports, PlayerReport{
		ID:           repID,
		TargetID:     targetVid.AuthorID,
		TargetName:   targetVid.AuthorName,
		ReporterID:   reporter.ID,
		ReporterName: reporter.Username,
		MessageID:    targetVid.ID,
		MessageText:  "[بلاغ فيديو] " + targetVid.Title,
		Reason:       reason,
		Timestamp:    ts,
	})
	_ = saveStoreLocked()
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "report": vrep})
}

func handleAdminVideoReports(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	store.mu.RLock()
	defer store.mu.RUnlock()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "reports": store.VideoReports})
}

func handleUserFollowToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		FollowerID string `json:"followerId"`
		TargetID   string `json:"targetId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	fID := strings.TrimSpace(req.FollowerID)
	tID := strings.TrimSpace(req.TargetID)
	if fID == "" || tID == "" || fID == tID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "طلب غير صالح"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	follower := findUserLocked(fID, "")
	target := findUserLocked(tID, "")
	if follower == nil || target == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "المستخدم غير موجود"})
		return
	}

	following := false
	if containsString(follower.State.FollowingIDs, target.ID) {
		follower.State.FollowingIDs = removeString(follower.State.FollowingIDs, target.ID)
		target.State.FollowerIDs = removeString(target.State.FollowerIDs, follower.ID)
		following = false
	} else {
		follower.State.FollowingIDs = append(follower.State.FollowingIDs, target.ID)
		if !containsString(target.State.FollowerIDs, follower.ID) {
			target.State.FollowerIDs = append(target.State.FollowerIDs, follower.ID)
		}
		following = true
	}
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"isFollowing":   following,
		"followerCount": len(target.State.FollowerIDs),
	})
}

func handleUserPublicProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	targetID := strings.TrimSpace(r.URL.Query().Get("id"))
	viewerID := strings.TrimSpace(r.URL.Query().Get("viewerId"))

	store.mu.RLock()
	defer store.mu.RUnlock()

	u := findUserLocked(targetID, "")
	if u == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحساب غير موجود"})
		return
	}

	totalVideos := 0
	totalLikes := 0
	totalViews := 0
	videos := make([]map[string]any, 0)
	for _, v := range store.Videos {
		if v.AuthorID == u.ID {
			totalLikes += len(v.LikedBy)
			totalViews += len(v.ViewedBy)
			if canViewVideoLocked(v, viewerID) {
				totalVideos++
				videos = append(videos, buildPublicVideoViewLocked(v, viewerID))
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"profile": map[string]any{
			"id":             u.ID,
			"username":       u.Username,
			"avatarUrl":      u.State.AvatarURL,
			"level":          u.State.Level,
			"followersCount": len(u.State.FollowerIDs),
			"followingCount": len(u.State.FollowingIDs),
			"isFollowing":    viewerID != "" && containsString(u.State.FollowerIDs, viewerID),
			"isSelf":         viewerID != "" && viewerID == u.ID,
			"totalVideos":    totalVideos,
			"totalLikes":     totalLikes,
			"totalViews":     totalViews,
			"allianceId":     u.State.AllianceID,
			"allianceName":   u.State.AllianceName,
			"allianceTag":    u.State.AllianceTag,
		},
		"videos": videos,
	})
}

func handleNotificationsList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	userID := strings.TrimSpace(r.URL.Query().Get("userId"))
	store.mu.RLock()
	defer store.mu.RUnlock()

	items := make([]VideoNotification, 0)
	unread := 0
	for _, n := range store.VideoNotifications {
		if n.RecipientID == userID {
			actor := findUserLocked(n.ActorID, "")
			if actor != nil {
				n.ActorName = actor.Username
				n.ActorAvatar = actor.State.AvatarURL
			}
			items = append(items, n)
			if !n.Read {
				unread++
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"notifications": items,
		"unreadCount":   unread,
	})
}

func handleNotificationsRead(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		UserID string `json:"userId"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	store.mu.Lock()
	defer store.mu.Unlock()
	for i := range store.VideoNotifications {
		if store.VideoNotifications[i].RecipientID == strings.TrimSpace(req.UserID) {
			store.VideoNotifications[i].Read = true
		}
	}
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func handleAlliancePublicView(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	alID := strings.TrimSpace(r.URL.Query().Get("id"))
	store.mu.RLock()
	defer store.mu.RUnlock()

	al := findAllianceLocked(alID)
	if al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحلف غير موجود"})
		return
	}

	leader := findUserLocked(al.LeaderID, "")
	leaderAvatar := ""
	leaderName := al.LeaderName
	if leader != nil {
		leaderName = leader.Username
		leaderAvatar = leader.State.AvatarURL
	}

	members := make([]map[string]any, 0, len(al.MemberIDs))
	for _, mid := range al.MemberIDs {
		mu := findUserLocked(mid, "")
		if mu == nil {
			continue
		}
		role := getMemberRoleLocked(al, mid)
		members = append(members, map[string]any{
			"id":        mu.ID,
			"username":  mu.Username,
			"avatarUrl": mu.State.AvatarURL,
			"level":     mu.State.Level,
			"role":      role,
			"roleLabel": getRoleLabel(role),
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"alliance": map[string]any{
			"id":           al.ID,
			"name":         al.Name,
			"tag":          al.Tag,
			"description":  al.Description,
			"leaderId":     al.LeaderID,
			"leaderName":   leaderName,
			"leaderAvatar": leaderAvatar,
			"memberCount":  len(members),
			"members":      members,
		},
	})
}

func handleAllianceChatGet(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	alID := strings.TrimSpace(r.URL.Query().Get("allianceId"))
	store.mu.RLock()
	defer store.mu.RUnlock()

	msgs := make([]AllianceChatMessage, 0)
	for _, m := range store.AllianceChats {
		if m.AllianceID == alID {
			mu := findUserLocked(m.UserID, "")
			if mu != nil {
				m.Username = mu.Username
				m.AvatarURL = mu.State.AvatarURL
			}
			msgs = append(msgs, m)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "messages": msgs})
}

func handleAllianceChatSend(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		AllianceID string `json:"allianceId"`
		UserID     string `json:"userId"`
		Text       string `json:"text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	text := strings.TrimSpace(req.Text)
	if text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "يرجى كتابة رسالة"})
		return
	}

	store.mu.Lock()
	defer store.mu.Unlock()
	u := findUserLocked(strings.TrimSpace(req.UserID), "")
	if u == nil {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "يجب تسجيل الدخول لإرسال رسالة"})
		return
	}
	al := findAllianceLocked(strings.TrimSpace(req.AllianceID))
	if al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحلف غير موجود"})
		return
	}

	role := "زائر"
	if rLabel := getMemberRoleLocked(al, u.ID); rLabel != "" {
		role = getRoleLabel(rLabel)
	}
	mID, _ := generateID("ach_")
	now := time.Now()
	msg := AllianceChatMessage{
		ID:         mID,
		AllianceID: al.ID,
		UserID:     u.ID,
		Username:   u.Username,
		AvatarURL:  u.State.AvatarURL,
		Role:       role,
		Text:       text,
		CreatedAt:  now.UnixMilli(),
		TimeStr:    now.Format("15:04"),
	}
	store.AllianceChats = append(store.AllianceChats, msg)
	_ = saveStoreLocked()
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "message": msg})
}



// ============ إدارة الرواتب والديون ونزع الوظائف للحلف ============
func handleAllianceSalaryFreeze(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ActorID string `json:"actorId"`
		Frozen  bool   `json:"frozen"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	actor := findUserLocked(strings.TrimSpace(req.ActorID), "")
	al := getUserAllianceLocked(actor)
	if actor == nil || al == nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "الحلف غير موجود"})
		return
	}
	if al.LeaderID != actor.ID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط قائد الحلف يمكنه تجميد أو استئناف الرواتب"})
		return
	}

	al.SalariesFrozen = req.Frozen
	notified := 0
	for _, mid := range al.MemberIDs {
		if mid == al.LeaderID {
			continue
		}
		isGen := getMemberRoleLocked(al, mid) == RoleGeneral
		_, isIntel := al.IntelAgents[mid]
		if !isGen && !isIntel {
			continue
		}
		emp := findUserLocked(mid, "")
		if emp == nil {
			continue
		}
		notified++
		if req.Frozen {
			msg := fmt.Sprintf("تنبيه نظامي من قائد الحلف (%s): سيتم تجميد رواتبكم مؤقتاً حتى تتعافى خزينة الحلف أو حساب القائد.", actor.Username)
			addMailToUserLocked(emp, "resources", "", "❄️ إشعار تجميد الرواتب مؤقتاً", "قيادة الحلف", msg, "<p>"+msg+"</p>")
		} else {
			msg := fmt.Sprintf("تنبيه نظامي من قائد الحلف (%s): تم إلغاء تجميد الرواتب وستُستأنف دورة الصرف الاعتيادية.", actor.Username)
			addMailToUserLocked(emp, "resources", "win", "✅ استئناف صرف الرواتب", "قيادة الحلف", msg, "<p>"+msg+"</p>")
		}
	}
	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "frozen": al.SalariesFrozen, "notified": notified})
}

func handleAlliancePayDebt(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ActorID  string `json:"actorId"`
		TargetID string `json:"targetId"`
		Source   string `json:"source"` // "treasury" or "pocket"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	actor := findUserLocked(strings.TrimSpace(req.ActorID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(actor)
	if actor == nil || target == nil || al == nil || target.State.AllianceID != al.ID {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "العضو أو الحلف غير موجود"})
		return
	}
	if al.LeaderID != actor.ID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط قائد الحلف يملك صلاحية سداد المستحقات"})
		return
	}
	if al.SalaryDebts == nil {
		al.SalaryDebts = map[string]int{}
	}
	owed := al.SalaryDebts[target.ID]
	if owed <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا توجد مستحقات متأخرة لهذا العضو"})
		return
	}

	sourceLabel := ""
	if req.Source == "treasury" {
		if al.TreasuryPearls < owed {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": fmt.Sprintf("خزينة الحلف لا تكفي (%d متاح من أصل %d لؤلؤة)", al.TreasuryPearls, owed)})
			return
		}
		al.TreasuryPearls -= owed
		sourceLabel = "خزينة الحلف"
	} else {
		if actor.State.Pearls < owed {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": fmt.Sprintf("رصيدك الشخصي لا يكفي (%d متاح من أصل %d لؤلؤة)", actor.State.Pearls, owed)})
			return
		}
		actor.State.Pearls -= owed
		sourceLabel = "حساب القائد الشخصي"
	}

	target.State.Pearls += owed
	delete(al.SalaryDebts, target.ID)

	msg := fmt.Sprintf("✅ تم دفع جميع مستحقاتك المتأخرة وقدرها +%d لؤلؤة بحرية بنجاح من %s بأمر من القائد (%s).", owed, sourceLabel, actor.Username)
	addMailToUserLocked(target, "resources", "win", "💰 تم صرف المستحقات المتأخرة", "قيادة الحلف", msg, "<p>"+msg+"</p>")

	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"paid":           owed,
		"source":         req.Source,
		"treasuryPearls": al.TreasuryPearls,
		"leaderPearls":   actor.State.Pearls,
	})
}

func handleAllianceDismiss(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"ok": false, "error": "الطريقة غير مسموحة"})
		return
	}
	var req struct {
		ActorID  string `json:"actorId"`
		TargetID string `json:"targetId"`
		Kind     string `json:"kind"` // "role", "intel", "all"
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "صيغة البيانات غير صحيحة"})
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()

	actor := findUserLocked(strings.TrimSpace(req.ActorID), "")
	target := findUserLocked(strings.TrimSpace(req.TargetID), "")
	al := getUserAllianceLocked(actor)
	if actor == nil || target == nil || al == nil || target.State.AllianceID != al.ID {
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "العضو أو الحلف غير موجود"})
		return
	}
	if al.LeaderID != actor.ID {
		writeJSON(w, http.StatusForbidden, map[string]any{"ok": false, "error": "فقط قائد الحلف يمكنه نزع الوظائف والرتب"})
		return
	}
	if target.ID == al.LeaderID {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "لا يمكن نزع وظيفة قائد الحلف"})
		return
	}

	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = "all"
	}
	dismissedParts := make([]string, 0)
	if kind == "intel" || kind == "all" {
		if _, ok := al.IntelAgents[target.ID]; ok {
			delete(al.IntelAgents, target.ID)
			dismissedParts = append(dismissedParts, "منصب المخبر السري")
		}
	}
	if kind == "role" || kind == "all" {
		curRole := getMemberRoleLocked(al, target.ID)
		if curRole != RoleMember {
			al.MemberRoles[target.ID] = RoleMember
			dismissedParts = append(dismissedParts, "رتبة "+getRoleLabel(curRole))
		}
	}
	if len(dismissedParts) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "العضو لا يشغل وظيفة أو رتبة قابلة للنزع"})
		return
	}

	msg := fmt.Sprintf("أصدر قائد الحلف (%s) قراراً بنزع وظيفتك (%s) وإعادتك إلى عضو بسيط.", actor.Username, strings.Join(dismissedParts, " و "))
	addMailToUserLocked(target, "resources", "", "📋 قرار إداري: نزع الوظيفة", "قيادة الحلف", msg, "<p>"+msg+"</p>")

	_ = saveStoreLocked()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "dismissed": dismissedParts})
}

func main() {
	if err := loadStore(); err != nil {
		log.Fatalf("فشل تحميل قاعدة البيانات: %v", err)
	}

	startPhysicsTicker()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/ping", withCORS(handlePing))
	mux.HandleFunc("/api/register", withCORS(handleRegister))
	mux.HandleFunc("/api/login", withCORS(handleLogin))
	mux.HandleFunc("/api/user", withCORS(handleUserProfile))
	mux.HandleFunc("/api/base/skin", withCORS(handleBaseSkin))
	mux.HandleFunc("/api/bases", withCORS(handleAllBases))

	mux.HandleFunc("/api/ship/build", withCORS(handleShipBuild))
	mux.HandleFunc("/api/ship/speedup", withCORS(handleShipSpeedUp))

	mux.HandleFunc("/api/combat/events", withCORS(handleCombatEvents))

	// الأحلاف المتقدمة
	mux.HandleFunc("/api/alliances", withCORS(handleAlliancesList))
	mux.HandleFunc("/api/alliances/create", withCORS(handleAllianceCreate))
	mux.HandleFunc("/api/alliances/join", withCORS(handleAllianceJoin))
	mux.HandleFunc("/api/alliances/leave", withCORS(handleAllianceLeave))
	mux.HandleFunc("/api/alliances/update", withCORS(handleAllianceUpdateInfo))
	mux.HandleFunc("/api/alliances/role", withCORS(handleAllianceMemberRole))
	mux.HandleFunc("/api/alliances/kick", withCORS(handleAllianceKick))
	mux.HandleFunc("/api/alliances/invite/send", withCORS(handleAllianceInviteSend))
	mux.HandleFunc("/api/alliances/invite/respond", withCORS(handleAllianceInviteRespond))
	mux.HandleFunc("/api/alliances/donate", withCORS(handleAllianceDonate))
	mux.HandleFunc("/api/alliances/tech/upgrade", withCORS(handleAllianceTechUpgrade))
	mux.HandleFunc("/api/alliances/reinforce", withCORS(handleAllianceReinforce))
	mux.HandleFunc("/api/alliances/intel/assign", withCORS(handleIntelAssign))
	mux.HandleFunc("/api/alliances/intel/bonus", withCORS(handleIntelBonus))
	mux.HandleFunc("/api/alliances/salary/freeze", withCORS(handleAllianceSalaryFreeze))
	mux.HandleFunc("/api/alliances/salary/pay-debt", withCORS(handleAlliancePayDebt))
	mux.HandleFunc("/api/alliances/dismiss", withCORS(handleAllianceDismiss))
	mux.HandleFunc("/api/intel/order/send", withCORS(handleSpyOrderSend))
	mux.HandleFunc("/api/intel/order/respond", withCORS(handleSpyOrderRespond))
	mux.HandleFunc("/api/intel/rally/create", withCORS(handleIntelRallyCreate))
	mux.HandleFunc("/api/spy/capture/action", withCORS(handleSpyCaptureAction))
	mux.HandleFunc("/api/base/tech/upgrade", withCORS(handlePersonalTechUpgrade))

	// الرسائل المباشرة والإبلاغات
	mux.HandleFunc("/api/dm/list", withCORS(handleDirectMessagesGet))
	mux.HandleFunc("/api/dm/send", withCORS(handleDirectMessagesSend))
	mux.HandleFunc("/api/report", withCORS(handleReportSubmit))

	// التجسس والهجوم والحشد وحالة العالم
	mux.HandleFunc("/api/spy/start", withCORS(handleSpyStart))
	mux.HandleFunc("/api/attack/start", withCORS(handleAttackStart))
	mux.HandleFunc("/api/rally/create", withCORS(handleRallyCreate))
	mux.HandleFunc("/api/rally/join", withCORS(handleRallyJoin))
	mux.HandleFunc("/api/world/state", withCORS(handleWorldState))

	// الإدارة والبريد
	mux.HandleFunc("/api/admin/users", withCORS(handleAdminUsers))
	mux.HandleFunc("/api/admin/ban", withCORS(handleAdminBan))
	mux.HandleFunc("/api/admin/mail/send", withCORS(handleAdminSendMail))
	mux.HandleFunc("/api/mail/system", withCORS(handleSystemMailGet))
	mux.HandleFunc("/api/mail/system/update", withCORS(handleSystemMailUpdate))

	// منصة warch videos
	_ = ensureUploadDirs()
	mux.HandleFunc("/api/videos/accept-rules", withCORS(handleVideoAcceptRules))
	mux.HandleFunc("/api/user/profile/update", withCORS(handleUserProfileUpdate))
	mux.HandleFunc("/api/videos/upload", withCORS(handleVideoUpload))
	mux.HandleFunc("/api/videos/list", withCORS(handleVideoList))
	mux.HandleFunc("/api/videos/get", withCORS(handleVideoGet))
	mux.HandleFunc("/api/videos/update", withCORS(handleVideoUpdate))
	mux.HandleFunc("/api/videos/delete", withCORS(handleVideoDelete))
	mux.HandleFunc("/api/videos/view", withCORS(handleVideoView))
	mux.HandleFunc("/api/videos/react", withCORS(handleVideoReact))
	mux.HandleFunc("/api/videos/comment", withCORS(handleVideoComment))
	mux.HandleFunc("/api/videos/report", withCORS(handleVideoReport))
	mux.HandleFunc("/api/admin/video-reports", withCORS(handleAdminVideoReports))
	mux.HandleFunc("/api/users/follow", withCORS(handleUserFollowToggle))
	mux.HandleFunc("/api/users/public", withCORS(handleUserPublicProfile))
	mux.HandleFunc("/api/notifications/list", withCORS(handleNotificationsList))
	mux.HandleFunc("/api/notifications/read", withCORS(handleNotificationsRead))
	mux.HandleFunc("/api/alliances/public", withCORS(handleAlliancePublicView))
	mux.HandleFunc("/api/alliances/chat", withCORS(handleAllianceChatGet))
	mux.HandleFunc("/api/alliances/chat/send", withCORS(handleAllianceChatSend))


	// خدمة الملفات المرفوعة والصفحات الثابتة
	mux.Handle("/uploads/", http.StripPrefix("/uploads/", http.FileServer(http.Dir("uploads"))))
	mux.Handle("/", http.FileServer(http.Dir(".")))

	fmt.Printf("سيرفر Go يعمل على %s (حفظ البيانات في %s)\n", listenAddr, dataFile)
	if err := func() error { p := os.Getenv("PORT"); if p == "" { return http.ListenAndServe(listenAddr, mux) }; return http.ListenAndServe("0.0.0.0:"+p, mux) }(); err != nil {
		log.Fatalf("خطأ في تشغيل السيرفر: %v", err)
	}
}