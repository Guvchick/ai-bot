package bot

import (
	"fmt"
	"strings"

	"ai-bot/internal/storage"
)

func promptWithHistory(history []storage.ConversationMessage, prompt string, maxMessageChars int) string {
	if len(history) == 0 {
		return prompt
	}

	var builder strings.Builder
	builder.WriteString("Учитывай контекст предыдущего диалога ниже. Если новый запрос не связан с контекстом, отвечай только на новый запрос.\n\n")
	builder.WriteString("Контекст:\n")
	for _, message := range history {
		role := "Пользователь"
		if message.Role == "assistant" {
			role = "Ассистент"
		}
		builder.WriteString(fmt.Sprintf("%s: %s\n", role, compactContextText(message.Content, maxMessageChars)))
	}
	builder.WriteString("\nНовый запрос пользователя:\n")
	builder.WriteString(prompt)
	return builder.String()
}

func compactContextText(text string, maxRunes int) string {
	text = strings.TrimSpace(text)
	if maxRunes <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes]) + "\n[контекст обрезан]"
}
