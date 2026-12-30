package realtime

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"go.uber.org/zap"
)

// ServiceInterface defines the business logic contract for devices.
type ServiceInterface interface {
	RegisterDevice(ctx context.Context, userID string, req DeviceRegisterRequest) (DeviceResponse, error)
	ListDevices(ctx context.Context, userID string) (DevicesListResponse, error)
	ListDevicesForCaller(ctx context.Context, userID, currentSessionID, currentDeviceID string) (DevicesListResponse, error)
	UpdateDevice(ctx context.Context, userID, idOrDeviceID string, req DeviceUpdateRequest) (DeviceResponse, error)
	HeartbeatDevice(ctx context.Context, userID, sessionID, deviceID string) (DeviceResponse, error)
	RevokeDevice(ctx context.Context, userID, deviceID string) error
	RevokeAllDevices(ctx context.Context, userID, currentDeviceID string) (RevokeAllDevicesResponse, error)
	RevokeAllDevicesForCaller(ctx context.Context, userID, currentDeviceID, currentSessionID string) (RevokeAllDevicesResponse, error)
}

// Service implements ServiceInterface.
type Service struct {
	repo     RepositoryInterface
	presence *PresenceManager
	relay    *RelayStore
	log      *zap.Logger
}

// NewService creates a new device service.
func NewService(repo RepositoryInterface, presence *PresenceManager, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{repo: repo, presence: presence, log: log}
}

// SetRelayStore attaches the shared durable relay store so device listing can
// include playback metadata and revocation can clear stale commands/state.
func (s *Service) SetRelayStore(relay *RelayStore) {
	s.relay = relay
}

func (s *Service) RegisterDevice(ctx context.Context, userID string, req DeviceRegisterRequest) (DeviceResponse, error) {
	if !ValidDeviceType(req.DeviceType) {
		req.DeviceType = DeviceTypeWeb
	}
	name := strings.TrimSpace(req.DeviceName)
	var namePtr *string
	if name != "" {
		namePtr = &name
	}

	device, err := s.repo.RegisterDevice(ctx, Device{
		UserID:       userID,
		DeviceID:     req.DeviceID,
		SessionID:    req.SessionID,
		DeviceName:   namePtr,
		DeviceType:   req.DeviceType,
		Capabilities: nil,
	})
	if err != nil {
		s.log.Warn("realtime service: register device failed",
			zap.String("user_id", userID), zap.String("device_id", req.DeviceID), zap.Error(err))
		return DeviceResponse{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not register device", nil)
	}

	if s.presence != nil {
		_ = s.presence.Heartbeat(ctx, userID, device.DeviceID, DeviceOnlineWindow)
	}

	resp := toDeviceResponse(device, true, true, false, nil)
	return resp, nil
}

func (s *Service) ListDevices(ctx context.Context, userID string) (DevicesListResponse, error) {
	return s.ListDevicesForCaller(ctx, userID, "", "")
}

func (s *Service) ListDevicesForCaller(ctx context.Context, userID, currentSessionID, currentDeviceID string) (DevicesListResponse, error) {
	// Refresh caller's device liveness on poll (Web polls GET /devices every 5s in serverless mode).
	if currentDeviceID != "" {
		_ = s.repo.UpdateDeviceLastSeenByDeviceID(ctx, userID, currentDeviceID)
		if s.presence != nil {
			_ = s.presence.Heartbeat(ctx, userID, currentDeviceID, DeviceOnlineWindow)
		}
	} else if currentSessionID != "" {
		if touchedDevID, err := s.repo.TouchSessionDevice(ctx, userID, currentSessionID); err == nil && touchedDevID != "" {
			if s.presence != nil {
				_ = s.presence.Heartbeat(ctx, userID, touchedDevID, DeviceOnlineWindow)
			}
		}
	}

	devices, err := s.repo.ListDevicesForUser(ctx, userID)
	if err != nil {
		s.log.Warn("realtime service: list devices failed",
			zap.String("user_id", userID), zap.Error(err))
		return DevicesListResponse{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not list devices", nil)
	}

	var onlineMap map[string]time.Time
	if s.presence != nil {
		onlineMap = s.presence.GetAllOnline(ctx, userID)
	}

	var globalState map[string]any
	var globalActiveID string
	if s.relay != nil {
		globalState = s.relay.GetState(ctx, userID)
		globalActiveID = extractString(globalState, "activeDeviceId")
	}

	now := time.Now()
	resp := DevicesListResponse{
		Devices: make([]DeviceResponse, 0, len(devices)),
		Total:   len(devices),
	}
	for _, d := range devices {
		isOnline := computeDeviceOnline(d, onlineMap, now)
		isCurrent := (currentDeviceID != "" && d.DeviceID == currentDeviceID) ||
			(currentDeviceID == "" && currentSessionID != "" && d.SessionID == currentSessionID)

		var playback *DevicePlaybackState
		if s.relay != nil {
			if devState := s.relay.GetDeviceState(ctx, userID, d.DeviceID); devState != nil {
				playback = toDevicePlaybackState(devState)
			} else if globalActiveID != "" && globalActiveID == d.DeviceID {
				playback = toDevicePlaybackState(globalState)
			}
		}

		isActive := isOnline && ((globalActiveID != "" && globalActiveID == d.DeviceID) || (playback != nil && playback.IsPlaying))
		resp.Devices = append(resp.Devices, toDeviceResponse(d, isOnline, isCurrent, isActive, playback))
	}
	return resp, nil
}

func (s *Service) UpdateDevice(ctx context.Context, userID, idOrDeviceID string, req DeviceUpdateRequest) (DeviceResponse, error) {
	if req.DeviceName == nil && req.DeviceType == nil {
		return DeviceResponse{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "deviceName or deviceType is required", nil)
	}
	var namePtr *string
	if req.DeviceName != nil {
		trimmed := strings.TrimSpace(*req.DeviceName)
		if trimmed == "" {
			return DeviceResponse{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "deviceName cannot be empty", nil)
		}
		namePtr = &trimmed
	}
	var typePtr *string
	if req.DeviceType != nil {
		t := strings.TrimSpace(*req.DeviceType)
		if !ValidDeviceType(t) {
			return DeviceResponse{}, apperrors.New(http.StatusBadRequest, apperrors.CodeBadRequest, "invalid deviceType", nil)
		}
		typePtr = &t
	}

	existing, err := s.repo.FindDeviceByIDOrDeviceID(ctx, userID, idOrDeviceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DeviceResponse{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "device not found", nil)
		}
		return DeviceResponse{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not find device", nil)
	}

	updated, err := s.repo.UpdateDevice(ctx, userID, existing.ID, namePtr, typePtr)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DeviceResponse{}, apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "device not found", nil)
		}
		return DeviceResponse{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not update device", nil)
	}

	var onlineMap map[string]time.Time
	if s.presence != nil {
		onlineMap = s.presence.GetAllOnline(ctx, userID)
	}
	isOnline := computeDeviceOnline(updated, onlineMap, time.Now())
	return toDeviceResponse(updated, isOnline, false, false, nil), nil
}

func (s *Service) HeartbeatDevice(ctx context.Context, userID, sessionID, deviceID string) (DeviceResponse, error) {
	if deviceID == "" {
		return DeviceResponse{}, nil
	}
	_ = s.repo.UpdateDeviceLastSeenByDeviceID(ctx, userID, deviceID)
	if s.presence != nil {
		_ = s.presence.Heartbeat(ctx, userID, deviceID, DeviceOnlineWindow)
	}
	d, err := s.repo.FindDeviceByDeviceID(ctx, userID, deviceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DeviceResponse{DeviceID: deviceID, Online: true, IsOnline: true}, nil
		}
		return DeviceResponse{}, err
	}
	isCurrent := sessionID != "" && d.SessionID == sessionID
	return toDeviceResponse(d, true, isCurrent, false, nil), nil
}

// TouchPresence refreshes the device's Redis online TTL without hitting Postgres.
// Used on high-frequency command polls and state updates to avoid DB latency spikes.
func (s *Service) TouchPresence(ctx context.Context, userID, deviceID string) {
	if deviceID == "" || s.presence == nil {
		return
	}
	_ = s.presence.Heartbeat(ctx, userID, deviceID, DeviceOnlineWindow)
}

func (s *Service) RevokeDevice(ctx context.Context, userID, idOrDeviceID string) error {
	device, err := s.repo.FindDeviceByIDOrDeviceID(ctx, userID, idOrDeviceID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "device not found", nil)
		}
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not find device", nil)
	}

	revoked, err := s.repo.RevokeDevice(ctx, device.ID)
	if err != nil {
		return apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not revoke device", nil)
	}
	if !revoked {
		return apperrors.New(http.StatusNotFound, apperrors.CodeNotFound, "device not found", nil)
	}

	// Remove presence, ensure DB row offline by PK, and clear queued commands/state.
	if s.presence != nil {
		_ = s.presence.Remove(ctx, userID, device.DeviceID)
	}
	_ = s.repo.SetDeviceOnline(ctx, device.ID, false)
	if s.relay != nil {
		s.relay.ClearCommands(ctx, userID, device.DeviceID)
		s.relay.ClearDeviceState(ctx, userID, device.DeviceID)
	}

	return nil
}

func (s *Service) RevokeAllDevices(ctx context.Context, userID, currentDeviceID string) (RevokeAllDevicesResponse, error) {
	return s.RevokeAllDevicesForCaller(ctx, userID, currentDeviceID, "")
}

func (s *Service) RevokeAllDevicesForCaller(ctx context.Context, userID, currentDeviceID, currentSessionID string) (RevokeAllDevicesResponse, error) {
	revokedIDs, err := s.repo.RevokeAllOtherDevicesForUser(ctx, userID, currentDeviceID, currentSessionID)
	if err != nil {
		return RevokeAllDevicesResponse{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not revoke devices", nil)
	}

	// Mark only other devices offline (never mark the caller's current device offline).
	_ = s.repo.MarkAllOtherDevicesOfflineForUser(ctx, userID, currentDeviceID, currentSessionID)

	for _, devID := range revokedIDs {
		if s.presence != nil {
			_ = s.presence.Remove(ctx, userID, devID)
		}
		if s.relay != nil {
			s.relay.ClearCommands(ctx, userID, devID)
			s.relay.ClearDeviceState(ctx, userID, devID)
		}
	}

	return RevokeAllDevicesResponse{Revoked: len(revokedIDs)}, nil
}

func computeDeviceOnline(d Device, onlineMap map[string]time.Time, now time.Time) bool {
	if d.RevokedAt != nil {
		return false
	}
	if expiry, ok := onlineMap[d.DeviceID]; ok && expiry.After(now) {
		return true
	}
	if d.Online && d.LastSeenAt != nil && now.Sub(*d.LastSeenAt) <= DeviceOnlineWindow {
		return true
	}
	return false
}

func toDeviceResponse(d Device, isOnline, isCurrent, isActive bool, playback *DevicePlaybackState) DeviceResponse {
	return DeviceResponse{
		ID:         d.ID,
		DeviceID:   d.DeviceID,
		DeviceName: d.DeviceName,
		DeviceType: d.DeviceType,
		Online:     isOnline,
		IsOnline:   isOnline,
		IsCurrent:  isCurrent,
		IsActive:   isActive,
		Playback:   playback,
		LastSeenAt: d.LastSeenAt,
		RevokedAt:  d.RevokedAt,
		CreatedAt:  d.CreatedAt,
		UpdatedAt:  d.UpdatedAt,
	}
}
