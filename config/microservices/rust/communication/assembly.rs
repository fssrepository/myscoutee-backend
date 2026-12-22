use myscoutee_base::{
    common::bootstrap::{Databases, Error},
    domain::{accounts, chat, email, localization, notifications},
};
use product::common;
use product::domain;

pub const DEFAULT_APK: i32 = 1;

pub async fn register(db: &Databases) -> Result<super::Assembly, Error> {
    for database in std::iter::once(&db.real).chain((!db.shared).then_some(&db.demo)) {
        notifications::config::ensure_grouped(
            database,
            "notificationTemplates",
            "templateKey",
            "notification_template_key_group",
            "notification_template_key",
        )
        .await?;
        notifications::config::ensure_rules(database).await?;
        chat::config::ensure_media_indexes(database).await?;
        domain::email::service::scheduled_message_worker::ensure_indexes(database).await?;
    }
    let mut login = accounts::AccountLogin::start(db).await?;
    login.workspace = Some(domain::accounts::service::community_group_profiles::select);
    login.notifications = notifications::Routing {
        parameters: Some(common::config::platform_parameters::notifications),
        workspaces: Some(domain::groups::service::group_directory::notification_workspaces),
    };
    let login = std::sync::Arc::new(login);
    let inbox = accounts::transport::account_notifications::NOTIFICATIONS.client()?;
    let chat_state =
        chat::controller::chats::ChatState::new(&login, domain::chat::config::presentation())
            .with_inbox(inbox.clone());
    let registries = notifications::service::scheduled_jobs(db, true);
    common::config::mongo::admin_projection_signal_outbox::start_producer(
        db,
        &registries,
        "notifications",
    )
    .await?;
    let connected = chat_state.clone();
    notifications::service::notification_outbox_worker::start_with_accounts(
        &registries,
        &login,
        std::sync::Arc::new(move |demo, chat, user| connected.connected(demo, chat, user)),
        Some(inbox.clone()),
    );
    let observer = accounts::service::profile_status_work::StatusObserver {
        changed: domain::affinity::service::affinity_recompute_task::admin_status_changed,
        support: std::sync::Arc::new({
            let state = chat_state.clone();
            let redis = db.redis.clone();
            move |store, demo, user, message| {
                let state = state.clone();
                let redis = redis.clone();
                Box::pin(async move {
                    let chats = state.for_profile(&store, &redis, demo, &user);
                    domain::chat::service::support_conversation::send_admin_support_message(
                        &chats, &user, &message, "blocked",
                    )
                    .await
                    .is_ok()
                })
            }
        }),
    };
    let (localized, labels) = localization::routes_with_caches(db)
        .await
        .map_err(|_| "cannot load localization")?;
    for registry in &registries {
        let stream = if registry.demo {
            &db.demo_changes
        } else {
            &db.changes
        };
        domain::email::service::promotional_email_planner::watch(
            stream,
            registry.clone(),
            login.clone(),
            labels[usize::from(registry.demo)].clone(),
        );
        domain::email::service::promotional_email_delivery_processor::watch(
            stream,
            registry.clone(),
            labels[usize::from(registry.demo)].clone(),
        );
        domain::email::service::scheduled_message_worker::watch(
            stream,
            registry.clone(),
            login.clone(),
            observer.clone(),
            labels[usize::from(registry.demo)].clone(),
        );
    }
    let routes = localized
        .merge(localization::transport::routes(labels.clone())?)
        .merge(email::controller::routes(login.clone(), labels.clone()))
        .merge(chat::transport::chat_privacy::routes(db)?)
        .merge(notifications::transport::notification_privacy::routes(db)?)
        .merge(chat::controller::chat_devices::remote_routes(
            login.clone(),
        )?)
        .merge(chat::controller::chats::routes(
            login.clone(),
            chat_state.clone(),
        ))
        .merge(domain::chat::controller::chats::routes(
            login.clone(),
            chat_state.clone(),
        ))
        .merge(domain::chat::controller::resource_conversations::routes(
            login.clone(),
            chat_state.clone(),
        ))
        .merge(domain::chat::controller::support_chats::routes(
            login.clone(),
            chat_state,
        ))
        .merge(
            notifications::controller::user_notifications::remote_routes(
                login.clone(),
                true,
                inbox,
            ),
        )
        .merge(
            domain::notifications::websocket::admin_notification_web_socket_handler::routes(
                login.clone(),
                &registries,
            ),
        );
    Ok((
        routes.merge(product::domain::email::transport::routes(db)?),
        None,
    ))
}
