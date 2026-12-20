package postgres

import (
	"context"
	"errors"

	"chawy-erp-api/internal/domain/auth"
	"chawy-erp-api/pkg/database"

	"gorm.io/gorm"
)

const authBootstrapLockID int64 = 0x617574685f626f6f

type AuthRepository struct {
	db *gorm.DB
}

func NewAuthRepository(db *gorm.DB) auth.Repository {
	return &AuthRepository{db: db}
}

func (r *AuthRepository) getDB(ctx context.Context) *gorm.DB {
	return database.GetDBFromContext(ctx, r.db)
}

func (r *AuthRepository) FindByEmail(ctx context.Context, email string) (*auth.User, error) {
	var user auth.User
	err := r.getDB(ctx).Where("email = ?", email).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

func (r *AuthRepository) FindByID(ctx context.Context, id uint) (*auth.User, error) {
	var user auth.User
	err := r.getDB(ctx).First(&user, id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &user, nil
}

func (r *AuthRepository) Create(ctx context.Context, user *auth.User) error {
	return r.getDB(ctx).Create(user).Error
}

func (r *AuthRepository) CreateWithBootstrapRole(ctx context.Context, user *auth.User) (string, error) {
	var assignedRole string
	err := r.getDB(ctx).Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", authBootstrapLockID).Error; err != nil {
				return err
			}
		}

		var count int64
		if err := tx.Model(&auth.User{}).Count(&count).Error; err != nil {
			return err
		}

		if count == 0 {
			assignedRole = "owner"
		} else {
			assignedRole = "sales"
		}

		user.Role = assignedRole
		return tx.Create(user).Error
	})
	return assignedRole, err
}

// FindActiveUserRole returns the user's current persisted role and active
// flag for per-request authorization checks (FULL-03).
func (r *AuthRepository) FindActiveUserRole(ctx context.Context, userID uint) (string, bool, error) {
	var user auth.User
	err := r.getDB(ctx).Select("role", "is_active").First(&user, userID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, nil
		}
		return "", false, err
	}
	return user.Role, user.IsActive, nil
}

func (r *AuthRepository) FindActiveUserStatus(ctx context.Context, userID uint) (string, bool, bool, error) {
	var user auth.User
	err := r.getDB(ctx).Select("role", "is_active", "must_reset_password").First(&user, userID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", false, false, nil
		}
		return "", false, false, err
	}
	return user.Role, user.IsActive, user.MustResetPassword, nil
}

func (r *AuthRepository) ExistsByEmail(ctx context.Context, email string) (bool, error) {
	var count int64
	err := r.getDB(ctx).Model(&auth.User{}).Where("email = ?", email).Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *AuthRepository) Count(ctx context.Context) (int64, error) {
	var count int64
	err := r.getDB(ctx).Model(&auth.User{}).Count(&count).Error
	return count, err
}

func (r *AuthRepository) FindAll(ctx context.Context) ([]*auth.User, error) {
	var users []*auth.User
	err := r.getDB(ctx).Order("id asc").Find(&users).Error
	return users, err
}

func (r *AuthRepository) Update(ctx context.Context, user *auth.User) error {
	return r.getDB(ctx).Save(user).Error
}

func (r *AuthRepository) UpdateStatus(ctx context.Context, id uint, isActive bool) error {
	return r.getDB(ctx).Model(&auth.User{}).Where("id = ?", id).Update("is_active", isActive).Error
}

func (r *AuthRepository) Delete(ctx context.Context, id uint) error {
	return r.getDB(ctx).Delete(&auth.User{}, id).Error
}
