/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { InterfaceLanguageCode } from './languages'

export const consoleApiTranslations: Record<
  InterfaceLanguageCode,
  Record<string, string>
> = {
  en: {
    'API key unavailable': 'API key unavailable',
    'Check that the key is enabled, has not expired and is allowed to make this request.':
      'Check that the key is enabled, has not expired and is allowed to make this request.',
    'API key restrictions': 'API key restrictions',
    'Check the permitted models and IP addresses for this key.':
      'Check the permitted models and IP addresses for this key.',
    'The client stopped this request. Retry if you still need a response.':
      'The client stopped this request. Retry if you still need a response.',
    'Starting price': 'Starting price',
    'This channel changed elsewhere. Copy your edits and reopen the channel before saving.':
      'This channel changed elsewhere. Copy your edits and reopen the channel before saving.',
    'Upstream balance error (24h)': 'Upstream balance error (24h)',
    'Daily limit (USD)': 'Daily limit (USD)',
    'Daily limit': 'Daily limit',
    'Resets at {{time}}': 'Resets at {{time}}',
    'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.':
      'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.',
    'Daily spending includes reserved quota and resets at midnight in Beijing.':
      'Daily spending includes reserved quota and resets at midnight in Beijing.',
    'Enter a valid amount or leave this field blank.':
      'Enter a valid amount or leave this field blank.',
    'Allow automatic group transfer': 'Allow automatic group transfer',
    'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.':
      'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.',
    'Review group transfer': 'Review group transfer',
    'Transfer pending': 'Transfer pending',
    'This key is paused until you review the group transfer.':
      'This key is paused until you review the group transfer.',
    'Reload this key to check its current group and price.':
      'Reload this key to check its current group and price.',
    'The replacement group is unavailable.':
      'The replacement group is unavailable.',
    'Declining keeps the key paused in its current group and turns off automatic transfer.':
      'Declining keeps the key paused in its current group and turns off automatic transfer.',
    'Decline and stay paused': 'Decline and stay paused',
    'Confirm transfer and enable': 'Confirm transfer and enable',
  },
  zhCN: {
    'API key unavailable': '密钥不可用',
    'Check that the key is enabled, has not expired and is allowed to make this request.':
      '请检查密钥是否已启用、仍在有效期内，并且有权发送此请求。',
    'API key restrictions': '密钥使用受限',
    'Check the permitted models and IP addresses for this key.':
      '请检查这把密钥允许使用的模型和 IP 地址。',
    'The client stopped this request. Retry if you still need a response.':
      '客户端已中断请求。如果仍需回复，请重试。',
    'Starting price': '起步价',
    'This channel changed elsewhere. Copy your edits and reopen the channel before saving.':
      '其他人已修改这个渠道。请先复制你的改动，重新打开渠道核对后再保存。',
    'Upstream balance error (24h)': '近 24 小时上游余额不足',
    'Daily limit (USD)': '每日限额（美元）',
    'Daily limit': '每日限额',
    'Resets at {{time}}': '重置时间 {{time}}',
    'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.':
      '每天北京时间零点重置。留空或填 0 表示不设日限额。',
    'Daily spending includes reserved quota and resets at midnight in Beijing.':
      '今日已用包含预留额度，每天北京时间零点重置。',
    'Enter a valid amount or leave this field blank.': '请输入有效金额或留空。',
    'Allow automatic group transfer': '允许自动转组',
    'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.':
      '原分组下线时，若接替分组的倍率相同或更低，自动转入。若倍率更高，密钥会暂停，等你确认后再启用。',
    'Review group transfer': '查看转组申请',
    'Transfer pending': '转组待确认',
    'This key is paused until you review the group transfer.':
      '这把密钥已暂停，请核对转组信息。',
    'Reload this key to check its current group and price.':
      '请重新加载密钥，核对最新分组和价格。',
    'The replacement group is unavailable.': '接替分组暂时不可用。',
    'Declining keeps the key paused in its current group and turns off automatic transfer.':
      '拒绝后密钥留在原分组，保持暂停，并关闭自动转组。',
    'Decline and stay paused': '拒绝并保持暂停',
    'Confirm transfer and enable': '确认转组并启用',
  },
  zhTW: {
    'API key unavailable': '金鑰無法使用',
    'Check that the key is enabled, has not expired and is allowed to make this request.':
      '請檢查金鑰是否已啟用、仍在有效期內，且有權傳送此請求。',
    'API key restrictions': '金鑰使用受限',
    'Check the permitted models and IP addresses for this key.':
      '請檢查此金鑰允許使用的模型和 IP 位址。',
    'The client stopped this request. Retry if you still need a response.':
      '用戶端已中斷請求。如仍需回覆，請重試。',
    'Starting price': '起始價',
    'This channel changed elsewhere. Copy your edits and reopen the channel before saving.':
      '其他人已修改此通道。請先複製你的變更，重新開啟通道核對後再儲存。',
    'Upstream balance error (24h)': '近 24 小時上游餘額不足',
    'Daily limit (USD)': '每日限額（美元）',
    'Daily limit': '每日限額',
    'Resets at {{time}}': '重設時間 {{time}}',
    'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.':
      '每天北京時間零點重設。留空或填 0 表示不設每日限額。',
    'Daily spending includes reserved quota and resets at midnight in Beijing.':
      '今日已用包含預留額度，每天北京時間零點重設。',
    'Enter a valid amount or leave this field blank.': '請輸入有效金額或留空。',
    'Allow automatic group transfer': '允許自動轉組',
    'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.':
      '原分組下線時，若接替分組的倍率相同或更低，則自動轉入。若倍率更高，金鑰會暫停，待你確認後再啟用。',
    'Review group transfer': '檢視轉組申請',
    'Transfer pending': '轉組待確認',
    'This key is paused until you review the group transfer.':
      '這把金鑰已暫停，請核對轉組資訊。',
    'Reload this key to check its current group and price.':
      '請重新載入金鑰，核對最新分組和價格。',
    'The replacement group is unavailable.': '接替分組暫時無法使用。',
    'Declining keeps the key paused in its current group and turns off automatic transfer.':
      '拒絕後金鑰留在原分組，保持暫停，並關閉自動轉組。',
    'Decline and stay paused': '拒絕並保持暫停',
    'Confirm transfer and enable': '確認轉組並啟用',
  },
  fr: {
    'API key unavailable': 'Clé API indisponible',
    'Check that the key is enabled, has not expired and is allowed to make this request.':
      'Vérifiez que la clé est active, valide et autorisée à envoyer cette requête.',
    'API key restrictions': 'Restrictions de la clé API',
    'Check the permitted models and IP addresses for this key.':
      'Vérifiez les modèles et adresses IP autorisés pour cette clé.',
    'The client stopped this request. Retry if you still need a response.':
      'Le client a interrompu la requête. Réessayez si vous attendez une réponse.',
    'Starting price': 'Prix de départ',
    'This channel changed elsewhere. Copy your edits and reopen the channel before saving.':
      'Ce canal a été modifié ailleurs. Copiez vos modifications et rouvrez le canal avant d’enregistrer.',
    'Upstream balance error (24h)': 'Solde fournisseur insuffisant (24 h)',
    'Daily limit (USD)': 'Plafond quotidien (USD)',
    'Daily limit': 'Plafond quotidien',
    'Resets at {{time}}': 'Réinitialisation à {{time}}',
    'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.':
      'Réinitialisé à minuit à Pékin. Laissez vide ou entrez 0 pour ne pas fixer de plafond quotidien.',
    'Daily spending includes reserved quota and resets at midnight in Beijing.':
      'Le total du jour inclut les réservations et se réinitialise à minuit à Pékin.',
    'Enter a valid amount or leave this field blank.':
      'Saisissez un montant valide ou laissez le champ vide.',
    'Allow automatic group transfer':
      'Autoriser le changement de groupe automatique',
    'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.':
      'Si ce groupe ferme, la clé passe au groupe de remplacement à tarif égal ou inférieur. Si le tarif augmente, elle reste suspendue en attendant votre accord.',
    'Review group transfer': 'Examiner le changement de groupe',
    'Transfer pending': 'En attente d’accord',
    'This key is paused until you review the group transfer.':
      'Cette clé est suspendue. Vérifiez les conditions du changement de groupe.',
    'Reload this key to check its current group and price.':
      'Rechargez cette clé pour vérifier son groupe et son tarif actuels.',
    'The replacement group is unavailable.':
      'Le groupe de remplacement est indisponible.',
    'Declining keeps the key paused in its current group and turns off automatic transfer.':
      'En cas de refus, la clé reste suspendue dans le groupe actuel et le transfert automatique est désactivé.',
    'Decline and stay paused': 'Refuser et maintenir la suspension',
    'Confirm transfer and enable': 'Confirmer et activer la clé',
  },
  ja: {
    'API key unavailable': 'API キーを使用できません',
    'Check that the key is enabled, has not expired and is allowed to make this request.':
      'キーが有効で、期限が切れておらず、このリクエストが許可されているか確認してください。',
    'API key restrictions': 'API キーの制限',
    'Check the permitted models and IP addresses for this key.':
      'このキーで許可されたモデルと IP アドレスを確認してください。',
    'The client stopped this request. Retry if you still need a response.':
      'クライアントがリクエストを中断しました。必要なら再試行してください。',
    'Starting price': '最低価格',
    'This channel changed elsewhere. Copy your edits and reopen the channel before saving.':
      '他の場所でチャネルが更新されました。変更をコピーし、チャネルを開き直してから保存してください。',
    'Upstream balance error (24h)': '上流の残高不足（24時間以内）',
    'Daily limit (USD)': '1 日の上限（米ドル）',
    'Daily limit': '1 日の上限',
    'Resets at {{time}}': '{{time}} にリセット',
    'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.':
      '北京時間の午前 0 時にリセットされます。空欄または 0 で 1 日の上限なし。',
    'Daily spending includes reserved quota and resets at midnight in Beijing.':
      '本日の利用額には予約分も含まれ、北京時間の午前 0 時にリセットされます。',
    'Enter a valid amount or leave this field blank.':
      '有効な金額を入力するか空欄にしてください。',
    'Allow automatic group transfer': 'グループの自動移行を許可',
    'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.':
      '移行先の倍率が同じか低ければ、グループ終了時に自動移行します。高くなる場合は確認までキーを停止します。',
    'Review group transfer': 'グループ移行を確認',
    'Transfer pending': '移行の確認待ち',
    'This key is paused until you review the group transfer.':
      'キーは停止中です。グループの移行内容を確認してください。',
    'Reload this key to check its current group and price.':
      'キーを再読み込みし、最新のグループと料金を確認してください。',
    'The replacement group is unavailable.':
      '移行先のグループは利用できません。',
    'Declining keeps the key paused in its current group and turns off automatic transfer.':
      '拒否すると、キーは現在のグループで停止したままとなり、自動移行も無効になります。',
    'Decline and stay paused': '拒否して停止を継続',
    'Confirm transfer and enable': '移行を確定して有効化',
  },
  ru: {
    'API key unavailable': 'Ключ API недоступен',
    'Check that the key is enabled, has not expired and is allowed to make this request.':
      'Проверьте, включён ли ключ, не истёк ли его срок и разрешён ли этот запрос.',
    'API key restrictions': 'Ограничения ключа API',
    'Check the permitted models and IP addresses for this key.':
      'Проверьте разрешённые для ключа модели и IP-адреса.',
    'The client stopped this request. Retry if you still need a response.':
      'Клиент прервал запрос. Повторите его, если ответ всё ещё нужен.',
    'Starting price': 'Начальная цена',
    'This channel changed elsewhere. Copy your edits and reopen the channel before saving.':
      'Канал изменён в другом сеансе. Скопируйте свои правки и заново откройте канал перед сохранением.',
    'Upstream balance error (24h)': 'Недостаток средств у провайдера за 24 ч',
    'Daily limit (USD)': 'Дневной лимит (USD)',
    'Daily limit': 'Дневной лимит',
    'Resets at {{time}}': 'Сброс в {{time}}',
    'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.':
      'Сбрасывается в полночь по Пекину. Оставьте пустым или введите 0, чтобы снять дневной лимит.',
    'Daily spending includes reserved quota and resets at midnight in Beijing.':
      'Дневной расход включает резервы и сбрасывается в полночь по Пекину.',
    'Enter a valid amount or leave this field blank.':
      'Укажите корректную сумму или оставьте поле пустым.',
    'Allow automatic group transfer':
      'Разрешить автоматический переход в другую группу',
    'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.':
      'При закрытии группы ключ автоматически перейдёт в новую группу с той же или меньшей ставкой. При повышении ставки ключ приостановится до подтверждения.',
    'Review group transfer': 'Проверить переход в другую группу',
    'Transfer pending': 'Ждёт подтверждения',
    'This key is paused until you review the group transfer.':
      'Ключ приостановлен. Проверьте условия перехода в другую группу.',
    'Reload this key to check its current group and price.':
      'Обновите данные ключа и проверьте текущую группу и цену.',
    'The replacement group is unavailable.': 'Новая группа недоступна.',
    'Declining keeps the key paused in its current group and turns off automatic transfer.':
      'При отказе ключ останется приостановленным в текущей группе, а автоматический переход отключится.',
    'Decline and stay paused': 'Отклонить и оставить на паузе',
    'Confirm transfer and enable': 'Подтвердить переход и включить',
  },
  vi: {
    'API key unavailable': 'Khóa API không khả dụng',
    'Check that the key is enabled, has not expired and is allowed to make this request.':
      'Kiểm tra xem khóa đã bật, còn hạn và được phép gửi yêu cầu này hay chưa.',
    'API key restrictions': 'Hạn chế của khóa API',
    'Check the permitted models and IP addresses for this key.':
      'Kiểm tra các mô hình và địa chỉ IP được phép dùng khóa này.',
    'The client stopped this request. Retry if you still need a response.':
      'Ứng dụng khách đã ngắt yêu cầu. Hãy thử lại nếu vẫn cần phản hồi.',
    'Starting price': 'Giá khởi điểm',
    'This channel changed elsewhere. Copy your edits and reopen the channel before saving.':
      'Kênh đã được sửa ở nơi khác. Sao chép thay đổi của bạn và mở lại kênh trước khi lưu.',
    'Upstream balance error (24h)': 'Thượng nguồn thiếu số dư trong 24 giờ qua',
    'Daily limit (USD)': 'Hạn mức hằng ngày (USD)',
    'Daily limit': 'Hạn mức hằng ngày',
    'Resets at {{time}}': 'Đặt lại lúc {{time}}',
    'Resets at midnight in Beijing. Leave blank or enter 0 for no daily limit.':
      'Đặt lại lúc nửa đêm theo giờ Bắc Kinh. Để trống hoặc nhập 0 để bỏ hạn mức ngày.',
    'Daily spending includes reserved quota and resets at midnight in Beijing.':
      'Chi tiêu trong ngày gồm cả phần tạm giữ và đặt lại lúc nửa đêm theo giờ Bắc Kinh.',
    'Enter a valid amount or leave this field blank.':
      'Nhập số tiền hợp lệ hoặc để trống.',
    'Allow automatic group transfer': 'Cho phép tự động chuyển nhóm',
    'If this group closes, move this key to a replacement at the same or lower rate. A higher rate pauses the key until you confirm.':
      'Nếu nhóm đóng, khóa sẽ tự chuyển sang nhóm thay thế có mức phí bằng hoặc thấp hơn. Nếu phí cao hơn, khóa tạm dừng đến khi bạn xác nhận.',
    'Review group transfer': 'Xem xét chuyển nhóm',
    'Transfer pending': 'Chờ xác nhận chuyển nhóm',
    'This key is paused until you review the group transfer.':
      'Khóa đã tạm dừng. Hãy xem thông tin chuyển nhóm.',
    'Reload this key to check its current group and price.':
      'Tải lại khóa để kiểm tra nhóm và giá hiện tại.',
    'The replacement group is unavailable.': 'Nhóm thay thế không khả dụng.',
    'Declining keeps the key paused in its current group and turns off automatic transfer.':
      'Nếu từ chối, khóa vẫn tạm dừng ở nhóm hiện tại và tính năng tự động chuyển nhóm sẽ tắt.',
    'Decline and stay paused': 'Từ chối và giữ tạm dừng',
    'Confirm transfer and enable': 'Xác nhận chuyển nhóm và bật khóa',
  },
}
