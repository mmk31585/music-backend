package realtime

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	apperrors "github.com/mmk31585/music-backend/internal/common/errors"
	"go.uber.org/zap"
)

// ServiceInterface defines the business logic contract for devices.
type ServiceInterface interface {
	RegisterDevice(ctx context.Context, userID string, req DeviceRegisterRequest) (DeviceResponse, error)
	ListDevices(ctx context.Context, userID string) (DevicesListResponse, error)
	RevokeDevice(ctx context.Context, userID, deviceID string) error
	RevokeAllDevices(ctx context.Context, userID, currentDeviceID string) (RevokeAllDevicesResponse, error)
}

// Service implements ServiceInterface.
type Service struct {
	repo     RepositoryInterface
	presence *PresenceManager
	log      *zap.Logger
}

// NewService creates a new device service.
func NewService(repo RepositoryInterface, presence *PresenceManager, log *zap.Logger) *Service {
	return &Service{repo: repo, presence: presence, log: log}
}

func (s *Service) RegisterDevice(ctx context.Context, userID string, req DeviceRegisterRequest) (DeviceResponse, error) {
	if !ValidDeviceType(req.DeviceType) {
		req.DeviceType = DeviceTypeWeb
	}

	device, err := s.repo.RegisterDevice(ctx, Device{
		UserID:       userID,
		DeviceID:     req.DeviceID,
		SessionID:    req.SessionID,
		DeviceName:   &req.DeviceName,
		DeviceType:   req.DeviceType,
		Capabilities: nil,
	})
	if err != nil {
		s.log.Warn("realtime service: register device failed",
			zap.String("user_id", userID), zap.String("device_id", req.DeviceID), zap.Error(err))
		return DeviceResponse{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not register device", nil)
	}

	return toDeviceResponse(device), nil
}

func (s *Service) ListDevices(ctx context.Context, userID string) (DevicesListResponse, error) {
	devices, err := s.repo.ListDevicesForUser(ctx, userID)
	if err != nil {
		s.log.Warn("realtime service: list devices failed",
			zap.String("user_id", userID), zap.Error(err))
		return DevicesListResponse{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not list devices", nil)
	}

	resp := DevicesListResponse{
		Devices: make([]DeviceResponse, 0, len(devices)),
		Total:   len(devices),
	}
	for _, d := range devices {
		resp.Devices = append(resp.Devices, toDeviceResponse(d))
	}
	return resp, nil
}

func (s *Service) RevokeDevice(ctx context.Context, userID, deviceID string) error {
	device, err := s.repo.FindDeviceByDeviceID(ctx, userID, deviceID)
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

	// Mark offline in presence and DB.
	_ = s.presence.Remove(ctx, userID, deviceID)
	_ = s.repo.SetDeviceOnline(ctx, deviceID, false)

	return nil
}

func (s *Service) RevokeAllDevices(ctx context.Context, userID, currentDeviceID string) (RevokeAllDevicesResponse, error) {
	count, err := s.repo.RevokeAllDevicesForUser(ctx, userID, currentDeviceID)
	if err != nil {
		return RevokeAllDevicesResponse{}, apperrors.New(http.StatusInternalServerError, apperrors.CodeInternal, "could not revoke devices", nil)
	}

	// Mark all offline for user except current.
	_ = s.repo.MarkAllDevicesOfflineForUser(ctx, userID)

	return RevokeAllDevicesResponse{Revoked: int(count)}, nil
}

func toDeviceResponse(d Device) DeviceResponse {
	return DeviceResponse{
		ID:         d.ID,
		DeviceID:   d.DeviceID,
		DeviceName: d.DeviceName,
		DeviceType: d.DeviceType,
		Online:     d.Online,
		LastSeenAt: d.LastSeenAt,
		RevokedAt:  d.RevokedAt,
		CreatedAt:  d.CreatedAt,
		UpdatedAt:  d.UpdatedAt,
	}
}
