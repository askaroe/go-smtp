package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"

	"github.com/askaroe/go-smtp/internal/sender"
	"github.com/askaroe/go-smtp/pkg/utils"
	"github.com/gin-gonic/gin"
)

type Handler struct {
	smtpSender sender.Sender
	logger     *utils.Logger
}

func NewHandler(smtpSender sender.Sender, logger *utils.Logger) *Handler {
	return &Handler{
		smtpSender: smtpSender,
		logger:     logger,
	}
}

func Health(c *gin.Context) {
	c.JSON(http.StatusOK, "health")
}

// SendEmail godoc
// @Summary Send email
// @Description Send an email with JSON body
// @Tags email
// @Accept json
// @Produce json
// @Param message body sender.Message true "Email message"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/v1/send-email [post]
func (h *Handler) SendEmail(c *gin.Context) {
	ctx := c.Request.Context()

	var req sender.Message
	if err := c.ShouldBindJSON(&req); err != nil {
		h.logger.Errorf("failed to bind json: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if err := h.smtpSender.Send(ctx, &req); err != nil {
		h.logger.Errorf("failed to send email: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "email sent"})
}

// SendEmailWithFile godoc
// @Summary Send email with attachment
// @Description Send an email with multipart/form-data containing a file and a JSON message field
// @Tags email
// @Accept multipart/form-data
// @Produce json
// @Param file formData file true "Attachment file"
// @Param json formData string true "Message JSON"
// @Success 200 {object} map[string]string
// @Failure 400 {object} map[string]string
// @Failure 500 {object} map[string]string
// @Router /api/v1/send-email-with-file [post]
func (h *Handler) SendEmailWithFile(c *gin.Context) {
	ctx := c.Request.Context()

	// 1) Parse file
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "file field is required: " + err.Error()})
		return
	}

	file, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cannot open uploaded file: " + err.Error()})
		return
	}
	defer file.Close()

	var buf bytes.Buffer
	if _, err := io.Copy(&buf, file); err != nil {
		h.logger.Errorf("failed to read uploaded file: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "cannot read uploaded file: " + err.Error()})
		return
	}
	fileBytes := buf.Bytes()

	// 2) Parse json field (message metadata)
	jsonStr := c.PostForm("json")
	if jsonStr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "json field is required"})
		return
	}

	var msg sender.Message
	if err := json.Unmarshal([]byte(jsonStr), &msg); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json field: " + err.Error()})
		return
	}

	// 3) Attach file to message
	contentType := fileHeader.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	att := sender.Attachment{
		Filename:    fileHeader.Filename,
		ContentType: contentType,
		Data:        fileBytes,
	}

	msg.Attachments = append(msg.Attachments, att)

	// 4) Send via SMTP
	if err := h.smtpSender.Send(ctx, &msg); err != nil {
		h.logger.Errorf("failed to send email with attachment: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "email with attachment sent"})
}
